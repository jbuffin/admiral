// A crew launch records the boat's access and its own launch flags on the boat's pane.
package launcher_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

type paneOps struct {
	*shipOps
	spec sessionhost.PaneSpec
}

func (o *paneOps) StartPane(ctx context.Context, session string, spec sessionhost.PaneSpec) (sessionhost.PaneID, error) {
	o.spec = spec
	return o.shipOps.StartPane(ctx, session, spec)
}

func newPaneRig(t *testing.T) (*gateRig, *paneOps) {
	t.Helper()
	r := newGateRig(t, "claude")
	exe := testexe.Program()
	docks := r.l.Config().Fleets[0].Harnesses
	for i := range docks {
		docks[i].Executable = exe
	}
	ops := &paneOps{shipOps: r.ops}
	r.l.Ops = ops
	return r, ops
}

func TestACrewLaunchRecordsTheDocksFlagsThenTheCallers(t *testing.T) {
	deny, model := []string{"--disallowedTools", "Edit"}, []string{"--model", "sonnet"}
	for _, c := range []struct {
		name, harness string
		dock, args    []string
		want          string
	}{
		{"read-only from the dock", "claude", deny, model, "readonly-tools"},
		{"read-only from the caller", "claude", model, deny, "readonly-tools"},
		{"a rule on the boat's own folder", "claude", model, []string{"--disallowedTools", "Edit(/{dir}/**)"}, "readonly-tools"},
		// Read before Codex is wrapped, which moves the flags behind a "--".
		{"a Codex caller's sandbox", "codex", []string{"--model", "gpt"}, []string{"-s", "read-only"}, "readonly-sandbox"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && slices.ContainsFunc(c.args, func(a string) bool { return strings.Contains(a, "{dir}") }) {
				t.Skip("Claude permission rules aren't read with Windows paths yet")
			}
			r, ops := newPaneRig(t)
			for i, d := range r.l.Config().Fleets[0].Harnesses {
				if d.Name == c.harness {
					r.l.Config().Fleets[0].Harnesses[i].Args = c.dock
				}
			}
			req := r.boat(c.harness)
			req.Autopilot = false
			// The rows that name the boat's folder can only know it here.
			for i, a := range c.args {
				c.args[i] = strings.ReplaceAll(a, "{dir}", req.Dir)
			}
			req.Args = slices.Clone(c.args)
			if err := r.l.LaunchCrew(req); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			if c.harness == "claude" && !slices.Contains(ops.spec.Command, "--settings") {
				t.Fatalf("command %q has no --settings of Admiral's, so this test proves nothing about it", ops.spec.Command)
			}
			if ops.spec.Access != c.want {
				t.Errorf("access = %q, want %s", ops.spec.Access, c.want)
			}
			if want := slices.Concat(c.dock, c.args); !slices.Equal(ops.spec.LaunchArgs, want) {
				t.Errorf("launch args = %q, want %q", ops.spec.LaunchArgs, want)
			}
		})
	}
}

func TestACodexBoatsAccessCountsConfigTomlButItsLaunchArgsDoNot(t *testing.T) {
	r, ops := newPaneRig(t)
	dock := r.l.Config().Fleets[0].Harnesses[1]
	if err := os.WriteFile(filepath.Join(dock.Env["CODEX_HOME"], "config.toml"), []byte("sandbox_mode = \"read-only\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := r.boat("codex")
	req.Autopilot = false
	req.Args = []string{"--model", "gpt"}
	if err := r.l.LaunchCrew(req); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	if ops.spec.Access != "readonly-sandbox" {
		t.Errorf("access = %q, want readonly-sandbox", ops.spec.Access)
	}
	if want := []string{"--model", "gpt"}; !slices.Equal(ops.spec.LaunchArgs, want) {
		t.Errorf("launch args = %q, want %q", ops.spec.LaunchArgs, want)
	}
}

func TestABoatsRoleAndPromptNeverChangeItsAccess(t *testing.T) {
	for _, role := range []string{"reviewer", "implementer"} {
		t.Run(role, func(t *testing.T) {
			r, ops := newPaneRig(t)
			req := r.boat("claude")
			req.Autopilot = false
			req.Role, req.Name = role, "read-only-"+role
			req.Prompt = "--disallowedTools Edit"
			if err := r.l.LaunchCrew(req); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			if ops.spec.Access != "writer" {
				t.Errorf("access = %q, want writer", ops.spec.Access)
			}
			if len(ops.spec.LaunchArgs) != 0 {
				t.Errorf("launch args = %q, want none: the prompt is not a flag", ops.spec.LaunchArgs)
			}
		})
	}
}

func TestACrewLaunchRecordsNoSecretFromTheFlags(t *testing.T) {
	r, ops := newPaneRig(t)
	r.l.Config().Fleets[0].Harnesses[0].Args = []string{"--mcp-config", `{"k":"fake-token-work-2"}`, "--disallowedTools"}
	req := r.boat("claude")
	req.Autopilot = false
	req.Args = []string{"fake-token-work-2"}
	if err := r.l.LaunchCrew(req); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	if want := []string{"--mcp-config", "\u2026", "--disallowedTools", "\u2026"}; !slices.Equal(ops.spec.LaunchArgs, want) {
		t.Errorf("launch args = %q, want %q", ops.spec.LaunchArgs, want)
	}
}

// Over what one tmux command holds once recorded, but under what the launch command may be.
func TestACrewLaunchRefusesFlagsTooLongToRecord(t *testing.T) {
	r, ops := newPaneRig(t)
	req := r.boat("claude")
	req.Autopilot = false
	req.Args = []string{"--allowedTools", strings.Repeat("a", 12500)}

	err := r.l.LaunchCrew(req)

	if err == nil || ops.opened != 0 {
		t.Fatalf("LaunchCrew = %v with %d windows, want a refusal and none", err, ops.opened)
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "prompt is too long") || (!strings.Contains(msg, "--arg") && !strings.Contains(msg, "launch arg") && !strings.Contains(msg, "flags")) {
		t.Errorf("refusal %q does not blame the launch arguments", err)
	}
}
