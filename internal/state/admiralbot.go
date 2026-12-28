package state

import (
	"slices"
	"time"
)

// The statuses of a message AdmiralBot sent a ship.
const (
	MessageWaiting     = "waiting"
	MessageDelivered   = "delivered"
	MessageUndelivered = "undelivered"
	// MessageUnconfirmed may have reached the ship, so it is never typed again.
	MessageUnconfirmed = "unconfirmed"
)

// settledKept bounds the messages no longer waiting that are held per session.
const settledKept = 50

// AdmiralBotMessage is one of AdmiralBot's messages to a ship.
type AdmiralBotMessage struct {
	ID     string    `json:"id"`
	Fleet  string    `json:"fleet"` // whose chat shows it
	Text   string    `json:"text"`
	At     time.Time `json:"at"` // when it started waiting
	Seq    uint64    `json:"seq"`
	Status string    `json:"status"`
	Nudge  bool      `json:"nudge,omitempty"`  // Admiral's own, for a stalled ship: typed with no reply line
	Stop   string    `json:"stop,omitempty"`   // the one stop a nudge may be typed at
	Sign   string    `json:"sign,omitempty"`   // the stall sign a nudge is for
	Notice bool      `json:"notice,omitempty"` // Admiral's own word on the ship's PRs: typed with no reply line
}

// AddAdmiralBotMessage records a waiting message and writes the file now: the sender is told it will reach the ship.
func (s *Store) AddAdmiralBotMessage(session, fleet, id, text string, at time.Time) error {
	return s.addMessage(session, AdmiralBotMessage{ID: id, Fleet: fleet, Text: text, At: at})
}

// AddNudge is AddAdmiralBotMessage for Admiral's own message to a stalled ship.
func (s *Store) AddNudge(session, fleet, id, text, stop, sign string, at time.Time) error {
	return s.addMessage(session, AdmiralBotMessage{ID: id, Fleet: fleet, Text: text, At: at, Nudge: true, Stop: stop, Sign: sign})
}

// AddNotice is AddAdmiralBotMessage for Admiral's own word on a running ship's PRs.
func (s *Store) AddNotice(session, fleet, id, text string, at time.Time) error {
	return s.addMessage(session, AdmiralBotMessage{ID: id, Fleet: fleet, Text: text, At: at, Notice: true})
}

func (s *Store) addMessage(session string, msg AdmiralBotMessage) error {
	s.mu.Lock()
	var seq uint64
	for _, list := range s.data.AdmiralBotMessages {
		for _, m := range list {
			seq = max(seq, m.Seq)
		}
	}
	if s.data.AdmiralBotMessages == nil {
		s.data.AdmiralBotMessages = map[string][]AdmiralBotMessage{}
	}
	msg.Seq, msg.Status = seq+1, MessageWaiting
	s.data.AdmiralBotMessages[session] = append(s.data.AdmiralBotMessages[session], msg)
	s.mu.Unlock()
	return s.Flush()
}

// AdmiralBotMessages is a session's messages, oldest first.
func (s *Store) AdmiralBotMessages(session string) []AdmiralBotMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.AdmiralBotMessages[session])
}

// WaitingAdmiralBotSessions names the sessions with a message still waiting.
func (s *Store) WaitingAdmiralBotSessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for session, list := range s.data.AdmiralBotMessages {
		if slices.ContainsFunc(list, waiting) {
			out = append(out, session)
		}
	}
	return out
}

func waiting(m AdmiralBotMessage) bool { return m.Status == MessageWaiting }

// RemoveAdmiralBotMessage forgets a message that was never sent.
func (s *Store) RemoveAdmiralBotMessage(session, id string) error {
	s.mu.Lock()
	list := slices.DeleteFunc(slices.Clone(s.data.AdmiralBotMessages[session]),
		func(m AdmiralBotMessage) bool { return m.ID == id })
	if len(list) == 0 {
		delete(s.data.AdmiralBotMessages, session)
	} else {
		s.data.AdmiralBotMessages[session] = list
	}
	s.mu.Unlock()
	return s.Flush()
}

// SettleAdmiralBotMessage gives a message its final status and writes the file now, so a restart never types it twice.
func (s *Store) SettleAdmiralBotMessage(session, id, status string) error {
	s.mu.Lock()
	list := slices.Clone(s.data.AdmiralBotMessages[session])
	i := slices.IndexFunc(list, func(m AdmiralBotMessage) bool { return m.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return nil
	}
	list[i].Status = status
	settled := 0
	for _, m := range list {
		if !waiting(m) {
			settled++
		}
	}
	list = slices.DeleteFunc(list, func(m AdmiralBotMessage) bool {
		if waiting(m) || settled <= settledKept {
			return false
		}
		settled--
		return true
	})
	s.data.AdmiralBotMessages[session] = list
	s.mu.Unlock()
	return s.Flush()
}

// DropSettledMessages forgets what was delivered, or never will be, to ships not in ships, once it is as old as before.
func (s *Store) DropSettledMessages(ships map[string]bool, before time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for session, list := range s.data.AdmiralBotMessages {
		if ships[session] {
			continue
		}
		kept := slices.DeleteFunc(slices.Clone(list), func(m AdmiralBotMessage) bool { return !waiting(m) && !m.At.After(before) })
		if len(kept) == len(list) {
			continue
		}
		if len(kept) == 0 {
			delete(s.data.AdmiralBotMessages, session)
		} else {
			s.data.AdmiralBotMessages[session] = kept
		}
		s.changed()
	}
}
