package launcher

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

// onEachSystem runs check with each system's way of matching names; fold is true where case is ignored.
func onEachSystem(t *testing.T, check func(t *testing.T, fold bool)) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			check(t, goos == "windows")
		})
	}
}

func spellings(env map[string]string, name string) int {
	n := 0
	for k := range env {
		if childenv.SameName(k, name) {
			n++
		}
	}
	return n
}

func TestAutopilotProtectsADocksFolderWhateverItsSpellingOnWindows(t *testing.T) {
	home := t.TempDir()
	testexe.SetHome(t, home)
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME"} {
		t.Setenv(v, "")
	}
	other := filepath.Join(home, "claude-work")
	own := config.Fleet{Key: "personal", Harnesses: []config.Harness{{Name: "codex",
		Env: map[string]string{"codex_home": filepath.Join(home, "codex-personal")}}}}
	work := config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: "claude",
		Env: map[string]string{"claude_config_dir": other}}}}
	onEachSystem(t, func(t *testing.T, fold bool) {
		ctx := ArgsContextFor(filepath.Join(home, ".admiral"), []config.Fleet{own, work}, own, "codex")
		err := AutopilotArgs(ctx, "codex", nil, []string{"--add-dir", other})
		if (err != nil) != fold {
			t.Errorf("--add-dir of the other fleet's Claude folder: err = %v", err)
		}
		if fold && spellings(ctx.DockEnv, "CODEX_HOME") != 1 {
			t.Errorf("DockEnv = %v, want one spelling of CODEX_HOME", ctx.DockEnv)
		}
	})
}

func TestACrewBoatsAccessExpandsTheDocksHomeWhateverItsSpellingOnWindows(t *testing.T) {
	for _, c := range []struct {
		goos, name, home, dir, want string
	}{
		{"windows", "UserProfile", `C:\Users\dock`, `C:\Users\dock\work`, "readonly-tools"},
		{"linux", "home", "/home/dock", "/home/dock/work", "writer"},
	} {
		t.Run(c.goos, func(t *testing.T) {
			ctx := ArgsContext{GOOS: c.goos, Home: t.TempDir(), DockEnv: map[string]string{c.name: c.home}}
			if got := CrewAccess(ctx, "claude", c.dir, nil, []string{"--disallowedTools", "Edit(~/work/**)"}); got != c.want {
				t.Errorf("CrewAccess = %q, want %q", got, c.want)
			}
		})
	}
}

type sessionEnv struct {
	sessionhost.Ops
}

func (sessionEnv) ReadSessionEnv(_ context.Context, _, name string) (string, error) {
	return "/session/" + name, nil
}

func TestACopilotBoatKeepsTheDocksHomesWhateverTheirSpellingOnWindows(t *testing.T) {
	onEachSystem(t, func(t *testing.T, fold bool) {
		dock := config.Harness{Env: map[string]string{"home": "/dock", "copilot_home": "/dock/copilot"}}
		got, err := copilotBoatDock(context.Background(), sessionEnv{}, "s", dock, nil, "linux")
		if err != nil {
			t.Fatal(err)
		}
		// Windows keeps the dock's two names; elsewhere the session's two stand beside them.
		want := 4
		if fold {
			want = 2
		}
		if len(got.Env) != want {
			t.Errorf("Env = %v, want %d names", got.Env, want)
		}
	})
}

func TestTheDocksOwnCompactWindowStandsWhateverItsSpellingOnWindows(t *testing.T) {
	onEachSystem(t, func(t *testing.T, fold bool) {
		own := map[string]string{"Claude_Code_Auto_Compact_Window": "150000"}
		env := map[string]string{"Claude_Code_Auto_Compact_Window": "150000"}
		defaultCompactWindow(env, own)
		if _, added := env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"]; added == fold {
			t.Errorf("env = %v", env)
		}
	})
}

// An empty value would send IdentityDir to the server's own variable.
func TestACopilotBoatWithNoCopilotHomeGetsTheDefaultOne(t *testing.T) {
	onEachSystem(t, func(t *testing.T, fold bool) {
		got, err := copilotBoatDock(context.Background(), emptySessionEnv{}, "s", config.Harness{}, nil, "linux")
		if err != nil {
			t.Fatal(err)
		}
		if got.Env["COPILOT_HOME"] != "~/.copilot" {
			t.Errorf("Env = %v, want COPILOT_HOME=~/.copilot", got.Env)
		}
	})
}

type emptySessionEnv struct {
	sessionhost.Ops
}

func (emptySessionEnv) ReadSessionEnv(context.Context, string, string) (string, error) {
	return "", nil
}

// Copilot on Windows keeps its home in USERPROFILE, which the dock may set and the launch may clear.
func TestACopilotBoatsHomeFollowsTheDocksProfileAndNeverAClearedOne(t *testing.T) {
	dock := config.Harness{Env: map[string]string{"USERPROFILE": "/dock"}}
	got, err := copilotBoatDock(context.Background(), sessionEnv{}, "s", dock, nil, "windows")
	if err != nil {
		t.Fatal(err)
	}
	if dir := config.IdentityDir("copilot", got.Env); got.Env["HOME"] != "/dock" {
		t.Errorf("HOME = %q (Copilot home %q), want the dock's profile", got.Env["HOME"], dir)
	}
	got, err = copilotBoatDock(context.Background(), profileOnly{}, "s", config.Harness{}, []string{"USERPROFILE"}, "windows")
	if err != nil {
		t.Fatal(err)
	}
	if got.Env["HOME"] != "" {
		t.Errorf("HOME = %q, want none from a cleared USERPROFILE", got.Env["HOME"])
	}
}

type profileOnly struct {
	sessionhost.Ops
}

func (profileOnly) ReadSessionEnv(_ context.Context, _, name string) (string, error) {
	if name == "USERPROFILE" {
		return "/session/profile", nil
	}
	return "", nil
}
