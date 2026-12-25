// Tests that the Codex and Copilot SessionStart hook commands stay as their harnesses already trust them.
package launcher

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Codex trusts a hook by its event and command, so any change here makes it ask the engineer to review the hook again.
func TestCodexSessionStartHookFlagIsTheOneCodexAlreadyTrusts(t *testing.T) {
	t.Parallel()
	const want = `hooks.SessionStart=[{hooks=[{type="command",command="admiral hook SessionStart"}]}]`
	flags := codexFlags()
	var got []string
	for i, f := range flags {
		if strings.HasPrefix(f, "hooks.SessionStart=") {
			got = append(got, strings.Join(flags[max(i-1, 0):i+1], " "))
		}
	}
	if !slices.Equal(got, []string{"-c " + want}) {
		t.Errorf("codex SessionStart flags = %q, want only %q", got, "-c "+want)
	}
}

func TestCopilotSessionStartRunsAdmiralHookSessionStart(t *testing.T) {
	t.Parallel()
	var s struct {
		Hooks map[string][]map[string]string `json:"hooks"`
	}
	raw := settingsJSON(t, copilotHooks("darwin", "").(map[string]any)["hooks"])
	if err := json.Unmarshal(raw, &s.Hooks); err != nil {
		t.Fatal(err)
	}
	got := s.Hooks["sessionStart"]
	if len(got) != 1 || len(got[0]) != 2 || got[0]["type"] != "command" || got[0]["bash"] != "admiral hook sessionStart" {
		t.Errorf("copilot sessionStart hooks = %v, want one command running admiral hook sessionStart", got)
	}
}
