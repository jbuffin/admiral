package cli

import (
	"bytes"
	"strings"
	"testing"
)

// Admiral tells a prompt's end from an earlier one's by when the hook's event raised it.
func TestACopilotPromptHookRecordsWhenItWasRaised(t *testing.T) {
	for _, c := range []struct{ event, payload, want string }{
		{"notification", `{"notification_type":"permission_prompt","timestamp":1798388000123}`, "set-option -p -t %4 @admiral-raised-at 1798388000123"},
		{"preToolUse", `{"toolName":"ask_user","timestamp":1798388000456}`, "set-option -p -t %4 @admiral-raised-at 1798388000456"},
		// Its answer can be hooked before the transcript has it, and must not read as a hidden question.
		{"postToolUse", `{"toolName":"ask_user"}`, "set-option -p -u -q -t %4 @admiral-raised-at"},
		{"postToolUse", `{"toolName":"ask_user"}`, "@admiral-answered-at "},
		{"postToolUse", `{"toolName":"powershell"}`, ""},
		{"userPromptSubmitted", `{}`, "set-option -p -u -q -t %4 @admiral-raised-at"},
		{"Notification", `{"notification_type":"permission_prompt","timestamp":1798388000789}`, ""},
	} {
		t.Run(c.event, func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4")
			var out, errOut bytes.Buffer
			if err := Hook([]string{c.event}, IO{In: strings.NewReader(c.payload), Out: &out, Err: &errOut}); err != nil {
				t.Fatal(err)
			}
			calls := strings.Join(r.calls(t), "\n")
			if c.want == "" && strings.Contains(calls, "raised-at") || !strings.Contains(calls, c.want) {
				t.Errorf("calls = %s\nwant %q", calls, c.want)
			}
		})
	}
}
