// A crew launch gives the args allowlist this machine's home, Admiral's and the fleet's harness dirs.
package launcher_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAnAutopilotBoatsAddDirIsHeldToTheCallersDirs(t *testing.T) {
	setup := func(t *testing.T) (*gateRig, string) {
		t.Helper()
		r := newGateRig(t, "claude")
		home := os.Getenv("HOME")
		exe := filepath.Join(t.TempDir(), "harness")
		testexe.Write(t, exe, "#!/bin/sh\n")
		envs := map[string]map[string]string{
			"claude":  {"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude-personal")},
			"codex":   {"CODEX_HOME": filepath.Join(home, "codex-home")},
			"copilot": {"COPILOT_HOME": filepath.Join(home, "copilot-home")},
		}
		docks := r.l.Config().Fleets[0].Harnesses
		for i := range docks {
			docks[i].Executable, docks[i].Env = exe, envs[docks[i].Name]
		}
		r.l.Home = filepath.Join(home, ".admiral")
		r.l.AutopilotGate = func(config.Fleet, string) error { return nil }
		for _, d := range []string{".admiral", ".claude-personal/teams/run", "copilot-home"} {
			if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cfg := r.l.Config()
		cfg.Fleets = append(cfg.Fleets, config.Fleet{Key: "other", Harnesses: []config.Harness{
			{Name: "codex", Env: map[string]string{"CODEX_HOME": filepath.Join(home, "codex-other")}}}})
		return r, home
	}

	t.Run("the pinned flags launch with the team dir", func(t *testing.T) {
		r, home := setup(t)
		req := r.boat("copilot")
		req.Args = []string{"--no-ask-user", "--allow-all-tools", "--add-dir", filepath.Join(home, ".claude-personal", "teams", "run")}
		if err := r.l.LaunchCrew(req); err != nil || r.ops.opened != 1 {
			t.Fatalf("LaunchCrew = %v with %d windows, want one window", err, r.ops.opened)
		}
	})

	for name, dir := range map[string]string{
		"admiral's home":                   ".admiral",
		"the boat dock's COPILOT_HOME":     "copilot-home",
		"another dock's CLAUDE_CONFIG_DIR": ".claude-personal",
		"another fleet's CODEX_HOME":       "codex-other",
	} {
		t.Run(name+" is refused", func(t *testing.T) {
			r, home := setup(t)
			req := r.boat("copilot")
			req.Args = []string{"--add-dir", filepath.Join(home, dir)}
			err := r.l.LaunchCrew(req)
			if err == nil || !strings.Contains(err.Error(), "--add-dir") || r.ops.opened != 0 {
				t.Fatalf("LaunchCrew = %v with %d windows, want --add-dir refused and none", err, r.ops.opened)
			}
		})
	}
}
