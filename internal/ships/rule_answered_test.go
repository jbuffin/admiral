package ships

// The needs-you stop of a Copilot prompt an allow rule answered.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestAPermissionStopThatLandsAfterTheRuleAnsweredIsCleared(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	tmuxtest.Go(t, p.s.Run)

	p.s.RuleAnswered("alpha")
	p.needsYou(permReason) // Copilot's notification hook is slower than the answer

	waitUntil(t, "the late permission stop is cleared", func() bool { return p.option("state") == "working" })
}
