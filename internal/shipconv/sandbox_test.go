package shipconv

// The sandbox warning a Copilot ship carries: per platform, by how the sandbox is on, and as it changes.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/ships"
)

func copilotToolCall(id, applied string) string {
	return `{"type":"tool.execution_complete","id":"e-` + id + `","timestamp":"2026-01-02T03:04:07.000Z","data":{"toolCallId":"` + id + `","success":true,"toolTelemetry":{"properties":{"sandboxApplied":"` + applied + `"}}}}` + "\n"
}

// serviceTails is the service's own Tails over the fixture's ships.
func serviceTails(f *fixture) *Tails {
	tails := f.svc.Tails()
	tails.list = tailsOf(f).list
	return tails
}

// sandboxedShip is a Copilot ship whose last tool call ran sandboxed; settings is its identity's settings.json, "" for none.
func sandboxedShip(t *testing.T, goos, settings string) (*fixture, string, *Tails) {
	t.Helper()
	f := newFixture(t)
	f.svc.goos = goos
	path := f.copilotPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if err := os.WriteFile(filepath.Join(f.cfg, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	appendTo(t, path, copilotAssistant(1, "Working.")+copilotToolCall("t1", "true"))
	f.copilotShip("pilot", path)
	tails := serviceTails(f)
	tails.Poll()
	return f, path, tails
}

func TestCopilotSandboxWarningNamesThePlatformAndHowTheSandboxIsOn(t *testing.T) {
	t.Parallel()
	// Copilot writes its settings.json with // comment lines.
	const saved = "// User settings.\n{\n  \"sandbox\": {\"enabled\": true}\n}\n"
	for name, c := range map[string]struct {
		goos, settings string
		want           ships.Sandbox
	}{
		"Mac, saved by the engineer":  {"darwin", saved, ships.Sandbox{Platform: "darwin", Cause: "saved"}},
		"Windows, saved":              {"windows", saved, ships.Sandbox{Platform: "windows", Cause: "saved"}},
		"no settings file":            {"darwin", "", ships.Sandbox{Platform: "darwin", Cause: "policy"}},
		"a saved setting that is off": {"darwin", `{"sandbox":{"enabled":false}}`, ships.Sandbox{Platform: "darwin", Cause: "policy"}},
		"a file that does not say":    {"windows", `{"model":"x"}`, ships.Sandbox{Platform: "windows", Cause: "policy"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, tails := sandboxedShip(t, c.goos, c.settings)
			if got := tails.Sandbox("pilot"); got == nil || *got != c.want {
				t.Errorf("Sandbox = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestCopilotSandboxWarningClearsAndPublishesWithTheTailUnchanged(t *testing.T) {
	t.Parallel()
	_, path, tails := sandboxedShip(t, "darwin", "")
	if tails.Sandbox("pilot") == nil {
		t.Fatal("Sandbox = nil after a sandboxed call, want the warning")
	}
	appendTo(t, path, copilotToolCall("t2", "false"))
	if !tails.Poll() {
		t.Error("Poll = false when the warning cleared, so no ships message would follow")
	}
	if got := tails.Sandbox("pilot"); got != nil {
		t.Errorf("Sandbox = %+v after an unsandboxed call, want nil", got)
	}
	appendTo(t, path, copilotToolCall("t3", "true"))
	if !tails.Poll() || tails.Sandbox("pilot") == nil {
		t.Errorf("Poll then Sandbox = %+v after the sandbox came back on, want a change and the warning", tails.Sandbox("pilot"))
	}
}

func TestLinuxCopilotShipsCarryNoSandboxWarning(t *testing.T) {
	t.Parallel()
	f, _, tails := sandboxedShip(t, "darwin", "")
	if tails.Sandbox("pilot") == nil {
		t.Fatal("Sandbox on a Mac = nil, want the warning")
	}
	f.svc.goos = "linux"
	linux := serviceTails(f)
	linux.Poll()
	if got := linux.Sandbox("pilot"); got != nil {
		t.Errorf("Sandbox on Linux = %+v, want nil", got)
	}
}

// Hooks a sandbox has stopped leave the pane saying nothing, so the transcript says whether a prompt is open.
func TestACopilotPermissionPromptReadsAsAwaitingApprovalUntilItCompletes(t *testing.T) {
	t.Parallel()
	f, path, _ := sandboxedShip(t, "windows", "")
	line := func(kind, data string) string {
		return `{"type":"permission.` + kind + `","id":"p-` + kind + `","timestamp":"2026-01-02T03:04:08.000Z","data":{"requestId":"r1",` + data + `}}` + "\n"
	}
	requested := line("requested", `"permissionRequest":{"toolCallId":"a-subagents-call"}`)
	appendTo(t, path, requested+`{"type":"session.resume","id":"p-resume","timestamp":"2026-01-02T03:04:09.000Z","data":{}}`+"\n")
	if f.svc.ApprovalPending("pilot", "") {
		t.Error("ApprovalPending = true after a resume left the prompt behind, want false")
	}
	appendTo(t, path, requested)
	if !f.svc.ApprovalPending("pilot", "") {
		t.Error("ApprovalPending = false with a permission prompt open, want true")
	}
	appendTo(t, path, line("completed", `"result":{"kind":"approved"}`))
	if f.svc.ApprovalPending("pilot", "") {
		t.Error("ApprovalPending = true after the prompt completed, want false")
	}
}
