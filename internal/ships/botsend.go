// AdmiralBot's words in a prompt Admiral gives a ship, held until the outcome log holds their record.
package ships

import (
	"slices"
	"sync"

	"github.com/jbuffin/admiral/internal/conversation"
)

// botSends has its own lock because a dropped record calls back on the caller's goroutine.
type botSends struct {
	mu        sync.Mutex
	bySession map[string][]conversation.Sent
}

// holdBotSend keeps a send that is about to be made. With no outcome log nothing is recorded, so nothing is held.
func (s *Service) holdBotSend(session string, sent conversation.Sent) {
	if s.Outcomes == nil {
		return
	}
	s.botSends.mu.Lock()
	defer s.botSends.mu.Unlock()
	if s.botSends.bySession == nil {
		s.botSends.bySession = map[string][]conversation.Sent{}
	}
	s.botSends.bySession[session] = append(s.botSends.bySession[session], sent)
}

func (s *Service) dropBotSend(session string, sent conversation.Sent) {
	s.botSends.mu.Lock()
	defer s.botSends.mu.Unlock()
	left := slices.DeleteFunc(s.botSends.bySession[session], func(h conversation.Sent) bool { return h == sent })
	if len(left) == 0 {
		delete(s.botSends.bySession, session)
		return
	}
	s.botSends.bySession[session] = left
}

// PendingBotSends is the ship's sends whose record is not written yet. Read it before the log, so a send is never in neither.
func (s *Service) PendingBotSends(session string) []conversation.Sent {
	s.botSends.mu.Lock()
	defer s.botSends.mu.Unlock()
	return slices.Clone(s.botSends.bySession[session])
}
