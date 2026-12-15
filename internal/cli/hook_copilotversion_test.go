// A Copilot ship's hook tells Admiral which Copilot version the pane runs.
package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestHookPutsCopilotsVersionOnThePane(t *testing.T) {
	for _, c := range []struct {
		name, version string
		want          bool
	}{
		{"set", "1.0.126", true},
		{"unset", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4")
			t.Setenv("COPILOT_CLI_BINARY_VERSION", c.version)
			var out, errOut bytes.Buffer
			if err := Hook([]string{"sessionStart"}, IO{In: strings.NewReader(`{}`), Out: &out, Err: &errOut}); err != nil {
				t.Fatal(err)
			}
			calls := strings.Join(r.calls(t), "\n")
			if got := strings.Contains(calls, sessionhost.CopilotVersionOption); got != c.want {
				t.Fatalf("version option written = %v, want %v; calls:\n%s", got, c.want, calls)
			}
			if c.want && !strings.Contains(calls, sessionhost.CopilotVersionOption+" 1.0.126") {
				t.Errorf("calls lack the version:\n%s", calls)
			}
		})
	}
}
