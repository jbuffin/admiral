// A routine's args meet the same autopilot allowlist as a crew boat's, saved and fired.
package routines_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/testexe"
)

func codexArgs(args ...string) func(*routines.Routine) {
	return func(r *routines.Routine) {
		onCodex(r)
		r.Do.Launch.Args = args
	}
}

func TestARoutinesCodexArgsAreVettedLikeACrewBoats(t *testing.T) {
	r := newRig(t)
	r.addCodex()
	r.acceptCodex()
	save := func(args ...string) error {
		in := launchRoutine()
		codexArgs(args...)(&in)
		_, err := r.store.Create("work", in)
		return err
	}
	if err := save("-s", "workspace-write", "-c", "sandbox_workspace_write.network_access=true", "-a", "never"); err != nil {
		t.Errorf("Create with the writer flags = %v, want it saved", err)
	}
	if err := save("-s", "danger-full-access"); !errors.Is(err, routines.ErrInvalid) || !strings.Contains(err.Error(), "danger-full-access") {
		t.Errorf("Create with danger-full-access = %v, want ErrInvalid naming it", err)
	}
}

// userHome puts Admiral's home under the user's, and returns the user's with a team dir in it.
func userHome(t *testing.T, r *rig) (home, team string) {
	t.Helper()
	home = filepath.Dir(r.home)
	testexe.SetHome(t, home)
	team = filepath.Join(home, "claude-cfg", "teams", "run")
	if err := os.MkdirAll(team, 0o755); err != nil {
		t.Fatal(err)
	}
	return home, team
}

func TestARoutinesAddDirIsHeldToItsMachinesDirs(t *testing.T) {
	r := newRig(t)
	r.addCodex()
	r.acceptCodex()
	home, team := userHome(t, r)
	fleets := r.store.Fleets
	r.store.Fleets = func(key string) (config.Fleet, bool) {
		f, ok := fleets(key)
		if ok && key == "play" {
			f.Harnesses = []config.Harness{{Name: "codex", Env: map[string]string{"CODEX_HOME": filepath.Join(home, "codex-play")}}}
		}
		for i := range f.Harnesses {
			if key != "work" {
				break
			}
			switch f.Harnesses[i].Name {
			case "claude":
				f.Harnesses[i].Env = map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, "claude-cfg")}
			case "codex":
				f.Harnesses[i].Env = map[string]string{"CODEX_HOME": filepath.Join(home, "codex-home")}
			}
		}
		return f, ok
	}
	save := func(dir string) error {
		in := launchRoutine()
		codexArgs("--add-dir", dir)(&in)
		_, err := r.store.Create("work", in)
		return err
	}
	if err := save(team); err != nil {
		t.Errorf("Create with the team dir = %v, want it saved", err)
	}
	for name, dir := range map[string]string{
		"admiral's home":             r.home,
		"the dock's CODEX_HOME":      filepath.Join(home, "codex-home"),
		"the claude dock's config":   filepath.Join(home, "claude-cfg"),
		"another fleet's CODEX_HOME": filepath.Join(home, "codex-play"),
	} {
		if err := save(dir); !errors.Is(err, routines.ErrInvalid) || !strings.Contains(err.Error(), "--add-dir") {
			t.Errorf("Create with %s = %v, want ErrInvalid for --add-dir", name, err)
		}
	}
}

func TestARoutineWithAnAddDirUnderHomeFires(t *testing.T) {
	h := newHarness(t)
	h.addCodex()
	h.acceptCodex()
	_, team := userHome(t, h.rig)
	r := h.act(codexArgs("-s", "workspace-write", "--add-dir", team, "-a", "never"))
	h.tickAt(at(0, 9, 0))
	h.wantLaunches(1)
	if got := h.latest(r); got.Outcome == routines.Failed {
		t.Errorf("trigger = %+v, want it not failed", got)
	}
}
