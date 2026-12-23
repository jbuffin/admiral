package conversation_test

// Whether Copilot's command sandbox is on, as the latest tool call that says so in events.jsonl has it.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
)

const (
	sandboxedCall   = `{"type":"tool.execution_complete","id":"e1","timestamp":"2026-01-02T03:04:05.000Z","data":{"toolCallId":"t1","success":true,"sandboxed":true,"toolTelemetry":{"properties":{"sandboxApplied":"true"}}}}` + "\n"
	unsandboxedCall = `{"type":"tool.execution_complete","id":"e2","timestamp":"2026-01-02T03:04:06.000Z","data":{"toolCallId":"t2","success":true,"toolTelemetry":{"properties":{"sandboxApplied":"false"}}}}` + "\n"
	silentCall      = `{"type":"tool.execution_complete","id":"e3","timestamp":"2026-01-02T03:04:07.000Z","data":{"toolCallId":"t3","success":true}}` + "\n"
	subagentCall    = `{"type":"tool.execution_complete","id":"e4","timestamp":"2026-01-02T03:04:08.000Z","data":{"toolCallId":"t4","parentToolCallId":"t0","success":true,"sandboxed":true,"toolTelemetry":{"properties":{"sandboxApplied":"true"}}}}` + "\n"
)

func TestTheLatestCopilotToolCallThatSaysSoSetsWhetherTheSandboxIsOn(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := conversation.NewReader(conversation.Options{Harness: "copilot"})
	var written string
	for _, step := range []struct {
		name, line string
		on         bool
	}{
		// No start line precedes these: a reader that begins mid-file still sees the sandbox.
		{"a sandboxed call", sandboxedCall, true},
		{"a call that does not say", silentCall, true},
		{"an unsandboxed call", unsandboxedCall, false},
		{"a subagent's sandboxed call", subagentCall, true},
	} {
		written += step.line
		if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := f.Stat()
		if err == nil {
			_, err = r.Refresh(f, info)
		}
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := r.SandboxApplied(); got != step.on {
			t.Errorf("after %s, SandboxApplied = %v, want %v", step.name, got, step.on)
		}
	}
}
