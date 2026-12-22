package launcher

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
)

func TestALaunchDropsEveryOwnedNameWhateverItsCaseOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			env := map[string]string{"admiral_autopilot": "1", "Admiral_Low_Stakes": "ask", "KEEP_ME": "1"}
			ownEnv(env, map[string]string{"ADMIRAL_LOW_STAKES": "advisor"})
			want := goos != "windows"
			for _, name := range []string{"admiral_autopilot", "Admiral_Low_Stakes"} {
				if _, kept := env[name]; kept != want {
					t.Errorf("%s kept = %v", name, kept)
				}
			}
			if env["ADMIRAL_LOW_STAKES"] != "advisor" || env["KEEP_ME"] != "1" {
				t.Errorf("env = %v", env)
			}
		})
	}
}

func TestAChatLosesAShipsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			env := map[string]string{"admiral_ship": "s", "Disable_Compact": "1", "Admiral_Home": "old", "KEEP_ME": "1"}
			unset := chatEnv(env, "home", "work", "claude", "4242")
			want := goos != "windows"
			for _, name := range []string{"admiral_ship", "Disable_Compact", "Admiral_Home"} {
				if _, kept := env[name]; kept != want {
					t.Errorf("%s kept = %v", name, kept)
				}
			}
			// Unsetting another spelling of a name the chat is given would take that away too.
			for name := range unset {
				if childenv.Has(env, name) {
					t.Errorf("%s is both set and unset", name)
				}
			}
			if env["ADMIRAL_HOME"] != "home" || env["KEEP_ME"] != "1" || !unset["ADMIRAL_SHIP"] {
				t.Errorf("env = %v, unset = %v", env, unset)
			}
		})
	}
}

func TestCopilotsDroppedVariablesAreDroppedInAnyCaseOnWindows(t *testing.T) {
	for goos, kept := range map[string]bool{"windows": false, "darwin": true, "linux": true} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			for _, name := range []string{"Gh_Token", "copilot_home", "Otel_Exporter"} {
				if got := CopilotEnvKept(name); got != kept {
					t.Errorf("CopilotEnvKept(%s) = %v", name, got)
				}
			}
		})
	}
}

func TestACodexChatHasOneCodexHomeWhateverTheDocksSpelling(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			env := map[string]string{"codex_home": "engineer"}
			chatEnv(env, "home", "work", "codex", "4242")
			if env["CODEX_HOME"] != ChatCodexHome("home", "work") {
				t.Errorf("CODEX_HOME = %q, want the chat's", env["CODEX_HOME"])
			}
			if _, kept := env["codex_home"]; kept != (goos != "windows") {
				t.Errorf("codex_home kept = %v", kept)
			}
		})
	}
}
