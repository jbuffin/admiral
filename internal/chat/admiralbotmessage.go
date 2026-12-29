package chat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jbuffin/admiral/internal/chatlog"
)

// PostAdmiralBotMessage logs what AdmiralBot sent a ship. The log holds no status: recent merges the one of the moment.
func (s *Service) PostAdmiralBotMessage(fleet, session, id, text, nudge string, at time.Time) error {
	if _, _, ok := s.Config().ChatFleet(fleet); !ok {
		return fmt.Errorf("no fleet %s", fleet)
	}
	fc := s.chat(fleet)
	name, first := session, ""
	if ship, ok := fc.listedShip(session); ok {
		name, first = cmp.Or(ship.Name, ship.Session), ship.FirstLaunched
	}
	fields := map[string]string{"ship": session, "name": name, "first_launched": first}
	if nudge != "" {
		fields["nudge"] = nudge
	}
	card, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if _, err := s.history().Append(fleet, chatlog.Entry{ID: id, Kind: chatlog.KindAdmiralBotMessage, Text: text, At: at, Card: card}); err != nil {
		return err
	}
	if s.Hub != nil {
		fc.broadcast()
	}
	return nil
}

// MessageStatusChanged sends a fleet's chat again: watch skips a chat that is off, which a window may have open.
func (s *Service) MessageStatusChanged(fleet string) {
	if _, _, ok := s.Config().ChatFleet(fleet); ok && s.Hub != nil {
		s.chat(fleet).broadcast()
	}
}

func (s *fleetChat) withMessageStatus(id string, card json.RawMessage) json.RawMessage {
	if s.AdmiralBotMessageStatus == nil {
		return card
	}
	var c map[string]json.RawMessage
	var ship string
	if json.Unmarshal(card, &c) != nil || json.Unmarshal(c["ship"], &ship) != nil {
		return card
	}
	status, ok := s.AdmiralBotMessageStatus(ship, id)
	if !ok {
		return card
	}
	c["status"], _ = json.Marshal(status)
	out, err := json.Marshal(c)
	if err != nil {
		return card
	}
	return out
}
