package ships

// The permission needs-you stop of a prompt an allow rule answered.

import (
	"context"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const permissionPromptReason = "notification:permission_prompt"

// ruledPane names one pane: two tmux servers can hand out the same pane id.
type ruledPane struct{ session, pane string }

// RuleSettled records a rule's answer to an item, so a card tap that repeats it types nothing.
func (s *Service) RuleSettled(session, itemID, requestID string, outcome conversation.AnswerOutcome) {
	s.sentAnswers.put(session, itemID, requestID, outcome)
}

// RuleAnswered clears the ship's permission stop, or remembers the answer for one that hasn't landed: Copilot's
// notification hook can be slower than the answer.
func (s *Service) RuleAnswered(session string) {
	sess, ok := s.find(session)
	if !ok || sess.PaneDead || sess.PaneID == "" {
		return
	}
	k := ruledPane{session, sess.PaneID}
	s.ruled.Store(k, true) // before the pane is read, so a stop landing meanwhile is still seen
	s.clearRuleStop(k)
}

func (s *Service) clearLateRuleStops() {
	var stopped []ruledPane
	s.ruled.Range(func(k, _ any) bool {
		p := k.(ruledPane)
		sess, ok := s.find(p.session)
		switch {
		case !ok || sess.PaneDead || sess.PaneID != p.pane:
			s.ruled.Delete(p)
		case sess.State == "needs_you" && sess.Reason == permissionPromptReason:
			stopped = append(stopped, p)
		}
		return true
	})
	for _, p := range stopped {
		s.clearRuleStop(p)
	}
}

// clearRuleStop uses the memory up on the first permission stop it sees, which stays when a prompt is still open.
func (s *Service) clearRuleStop(p ruledPane) {
	// Under the answer's lock and on the pane's own options, so a deny or a hook that just wrote a stop is not cleared.
	mu, _ := s.answering.LoadOrStore(p.pane, new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if _, ok := s.ruled.Load(p); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := s.readPaneOption(ctx, sessionhost.PaneID(p.pane), "state")
	if err != nil || state != "needs_you" {
		return
	}
	if reason, err := s.readPaneOption(ctx, sessionhost.PaneID(p.pane), "reason"); err != nil || reason != permissionPromptReason {
		return
	}
	s.ruled.Delete(p)
	if s.PermissionOpen != nil && s.PermissionOpen(p.session) {
		return
	}
	if err := s.setShipState(ctx, p.session, "working", ""); err == nil {
		_ = s.Host.SyncSession(ctx, p.session)
		s.broadcast()
	}
}
