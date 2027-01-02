package chat

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/inbox"
)

// record appends what the chat just showed: its transcript's messages, then its questions as
// cards. The log skips what it holds, so a transcript read again adds nothing.
func (s *fleetChat) record(snap Snapshot) {
	l := s.history()
	var err error
	restored := s.restoredCheck()
	s.th.mu.Lock()
	for _, m := range snap.Messages {
		at, _ := time.Parse(time.RFC3339Nano, m.At)
		thread, advance := s.th.classify(m, restored)
		isNew, e := l.Append(s.key, chatlog.Entry{ID: m.ID, Kind: m.Kind, Role: m.Role, Text: m.Text, At: at, Thread: thread})
		if e != nil {
			err = e
		} else if isNew {
			advance()
		}
	}
	s.th.mu.Unlock()
	for _, q := range snap.Questions {
		card, e := json.Marshal(q.Item)
		if e != nil {
			continue
		}
		if _, e := l.Append(s.key, chatlog.Entry{ID: "q-" + q.Item.ID, Kind: chatlog.KindQuestion, Text: title(q.Item), At: q.Item.Created, Card: card}); e != nil {
			err = e
		}
	}
	s.noteLogErr(err)
}

// markReset appends a reset marker. Everything the chat said before it is logged first,
// since a reset reads the chat before it acts.
func (s *fleetChat) markReset(text string) {
	_, err := s.history().Append(s.key, chatlog.Entry{ID: fmt.Sprintf("reset-%d", time.Now().UnixNano()), Kind: chatlog.KindReset, Text: text})
	s.noteLogErr(err)
}

// recent is the log's newest window as the session serves it.
func (s *fleetChat) recent() []Message {
	es, err := s.history().Recent(s.key, HistoryWindow)
	s.noteLogErr(err)
	out := make([]Message, 0, len(es))
	var open map[string]bool
	openNow := func() map[string]bool {
		if open == nil {
			open = map[string]bool{}
			if s.Inbox != nil {
				open = s.openItems(s.Inbox.List())
			}
		}
		return open
	}
	for _, e := range es {
		at := e.At
		if at.IsZero() {
			at = e.Logged
		}
		card := e.Card
		if e.Kind == chatlog.KindShipCard {
			card = s.withFindings(card)
		}
		if e.Kind == chatlog.KindNeedCard {
			card = s.withNeedState(e.ID, card, openNow)
		}
		if e.Kind == chatlog.KindAdmiralBotMessage {
			card = s.withMessageStatus(e.ID, card)
		}
		out = append(out, Message{ID: e.ID, Kind: e.Kind, Role: e.Role, Text: e.Text, At: at.UTC().Format(time.RFC3339Nano), Card: card, Thread: e.Thread})
	}
	return out
}

// withFindings marks a ship card whose voyage has kept findings; the log keeps the card as posted, since findings can arrive after it.
func (s *fleetChat) withFindings(card json.RawMessage) json.RawMessage {
	if s.Findings == nil {
		return card
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(card, &c) != nil {
		return card
	}
	var ship, first string
	if json.Unmarshal(c["ship"], &ship) != nil || json.Unmarshal(c["first_launched"], &first) != nil || c["station"] != nil || !s.Findings.Has(ship, first) {
		return card
	}
	c["findings"] = json.RawMessage("true")
	out, err := json.Marshal(c)
	if err != nil {
		return card
	}
	return out
}

// noteLogErr reports a failing log once until it works again.
func (s *fleetChat) noteLogErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err == nil:
		s.logErr = ""
	case s.logErr != err.Error():
		s.logErr = err.Error()
		log.Printf("admiral: chat %s: history log: %v", s.key, err)
	}
}

func title(it inbox.Item) string {
	var t string
	_ = json.Unmarshal(it.Field("title"), &t)
	return t
}
