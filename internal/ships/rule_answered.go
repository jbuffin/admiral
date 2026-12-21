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

// lateStopWindow is how long after a rule's answer a permission stop still reads as that prompt's hook landing late.
const lateStopWindow = 15 * time.Second

// ruledPane names one pane: two tmux servers can hand out the same pane id.
type ruledPane struct{ session, pane string }

// RuleSettled records a rule's answer to an item, so a card tap that repeats it types nothing.
func (s *Service) RuleSettled(session, itemID, requestID string, outcome conversation.AnswerOutcome) {
	s.sentAnswers.put(session, itemID, requestID, outcome)
}

// RuleAnswered clears the ship's permission stop, and the ones that land within lateStopWindow: Copilot's notification
// hook can be slower than the answer.
func (s *Service) RuleAnswered(session string) {
	sess, ok := s.find(session)
	if !ok || sess.PaneDead || sess.PaneID == "" {
		return
	}
	k := ruledPane{session, sess.PaneID}
	s.ruled.Store(k, s.now().Add(lateStopWindow)) // before the pane is read, so a stop landing meanwhile is still seen
	s.clearRuleStop(k)
}

func (s *Service) clearLateRuleStops() {
	var stopped []ruledPane
	s.ruled.Range(func(k, until any) bool {
		p := k.(ruledPane)
		sess, ok := s.find(p.session)
		switch {
		case !ok || sess.PaneDead || sess.PaneID != p.pane || s.now().After(until.(time.Time)):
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

// clearRuleStop keeps the memory after a clear, as one answered prompt's hook can land after another's. A stop with a
// prompt still open is that prompt's, and ends the memory: the person's own answer may be what comes next.
func (s *Service) clearRuleStop(p ruledPane) {
	// Under the answer's lock and on the pane's own options, so a deny or a hook that just wrote a stop is not cleared.
	mu, _ := s.answering.LoadOrStore(p.pane, new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if until, ok := s.ruled.Load(p); !ok || s.now().After(until.(time.Time)) {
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
	if s.PermissionOpen != nil && s.PermissionOpen(p.session) {
		s.ruled.Delete(p)
		return
	}
	if err := s.setShipState(ctx, p.session, "working", ""); err == nil {
		_ = s.Host.SyncSession(ctx, p.session)
		s.broadcast()
	}
}
