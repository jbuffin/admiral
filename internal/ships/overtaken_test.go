package ships

import (
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// overtakenPane is a working Copilot ship whose server still holds a prompt open.
func overtakenPane(t *testing.T) (*answerPane, *atomic.Int64) {
	t.Helper()
	p := newAnswerPane(t, "copilot", nil)
	mark := new(atomic.Int64)
	mark.Store(1)
	p.s.ServerOvertaken = func(string) (int64, string, bool) { return mark.Load(), "req-2", true }
	p.working()
	return p, mark
}

func TestAWorkingShipWithAnOvertakenPromptNeedsYouAgainUnderOneStop(t *testing.T) {
	t.Parallel()
	p, _ := overtakenPane(t)
	p.s.restoreOvertakenStops()
	if got, reason := p.option("state"), p.reason(); got != "needs_you" || reason != permissionPromptReason {
		t.Fatalf("pane = %s %s, want the permission stop back", got, reason)
	}
	stop := p.stopID()

	p.working() // the next parallel tool's hook
	p.s.restoreOvertakenStops()

	if got := p.stopID(); got != stop {
		t.Errorf("stop id = %q, then %q: one prompt raised two cards", stop, got)
	}
}

func TestAKeyTypedAtAnOvertakenPromptClearsItsStopUntilSomethingElseFinishes(t *testing.T) {
	t.Parallel()
	p, mark := overtakenPane(t)
	tmuxtest.Go(t, p.s.Run)
	waitUntil(t, "the stop back", func() bool { return p.option("state") == "needs_you" })
	waitUntil(t, "the ship shown as needing you", func() bool { sh, ok := p.s.Get("alpha"); return ok && sh.Status == StatusNeedsYou })

	if _, err := p.s.InputSeen("alpha"); err != nil {
		t.Fatal(err)
	}
	p.s.restoreOvertakenStops()
	if got := p.option("state"); got != "working" {
		t.Fatalf("state = %q after the key, want it left cleared", got)
	}

	mark.Store(2)
	waitUntil(t, "the stop back", func() bool { return p.option("state") == "needs_you" })
}

func TestAnOvertakenPromptReplacesNoStopButNone(t *testing.T) {
	t.Parallel()
	p, _ := overtakenPane(t)
	for _, reason := range []string{"stop", "question"} {
		p.needsYou(reason)
		p.s.restoreOvertakenStops()
		if got := p.reason(); got != reason {
			t.Errorf("reason = %q, want %q left", got, reason)
		}
	}
}
