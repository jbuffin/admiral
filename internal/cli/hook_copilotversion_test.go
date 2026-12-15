// A Copilot ship's hook tells Admiral which Copilot version the pane runs.
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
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
			// A tmux that also says the pane is Copilot's, for a hook that asks.
			bin := t.TempDir()
			testexe.Write(t, filepath.Join(bin, "tmux"),
				"#!/bin/sh\necho \"$@\" >> '"+r.log+"'\ncase \"$*\" in *@admiral-harness*) echo copilot;; esac\n")
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4")
			t.Setenv("COPILOT_CLI_BINARY_VERSION", c.version)
			var out, errOut bytes.Buffer
			if err := Hook([]string{"sessionStart"}, IO{In: strings.NewReader(`{"source":"new","sessionId":"fake-session-1"}`), Out: &out, Err: &errOut}); err != nil {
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
