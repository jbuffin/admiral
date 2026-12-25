// Tests that the hook command Codex is given runs under PowerShell in a ship's environment.
package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// recordingHost is a session host that starts nothing and keeps what it was asked to start.
type recordingHost struct {
	sessionhost.Ops
	spec sessionhost.SessionSpec
}

func (*recordingHost) EnsureFleet(context.Context, string) error          { return nil }
func (*recordingHost) AwaitRead(context.Context, string) error            { return nil }
func (*recordingHost) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, nil }
func (*recordingHost) Unreadable() []string                               { return nil }
func (*recordingHost) SyncSocket(context.Context, string) error           { return nil }
func (h *recordingHost) StartSession(_ context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	h.spec = spec
	return "%1", nil
}

// launchCodexShip launches a Codex ship from a new home and returns the start the session host was asked for.
func launchCodexShip(t *testing.T) (home string, spec sessionhost.SessionSpec) {
	t.Helper()
	// Short: a fleet's socket path under t.TempDir is longer than the launcher allows.
	dir, err := os.MkdirTemp("", "cx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	work, home := t.TempDir(), filepath.Join(dir, "a home")
	linkTestAdmiral(t, dir, home)
	t.Setenv("ADMIRAL_HOME", home)
	codex := filepath.Join(dir, "codex.exe")
	if err := os.WriteFile(codex, []byte("never run"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "codex", Executable: codex, Found: true,
			Env: map[string]string{"CODEX_HOME": t.TempDir(), hookMain: "1"}}}}}}
	host := &recordingHost{}
	// The host stands in for tmux, which is only named; its empty folder lands on PATH.
	l := &launcher.Launcher{Tmux: filepath.Join(t.TempDir(), "tmux.exe"), Socket: filepath.Join(home, "tmux.sock"),
		Home: home, Fleets: host, Ops: host, Config: func() *config.Config { return cfg }}
	if _, err := l.Launch(launcher.Request{Fleet: "work", Harness: "codex", Dir: work, Skill: launcher.Skill{Kind: "none"}}); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	return home, host.spec
}

// hookCommandOf is the command Codex is told to run for event.
func hookCommandOf(t *testing.T, argv []string, event string) string {
	t.Helper()
	command := regexp.MustCompile(`command="([^"]*)"`)
	for _, arg := range argv {
		if m := command.FindStringSubmatch(arg); m != nil && strings.HasPrefix(arg, "hooks."+event+"=") {
			return m[1]
		}
	}
	t.Fatalf("argv = %q, want a %s hook", argv, event)
	return ""
}

func TestTheCodexHookCommandRunsAdmiralUnderPowerShell(t *testing.T) {
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				if shell == "powershell.exe" {
					t.Fatalf("%s is not on PATH: %v", shell, err)
				}
				t.Skipf("%s is not on PATH", shell)
			}
			// Only the ship's own folders can supply admiral, so an installed one can't pass for it.
			t.Setenv("PATH", filepath.Join(os.Getenv("SystemRoot"), "System32"))
			home, spec := launchCodexShip(t)
			// An open prompt that only a payload read from stdin closes.
			const ask = `[{"id":"ask-1","ship":%q,"key":"Bash","harness":"codex"}]`
			if err := permlog.Append(home, spec.Name, permlog.Event{Ev: "ask", ID: "ask-1", Harness: "codex", Call: &permlog.Call{Tool: "Bash"}}); err != nil {
				t.Fatal(err)
			}
			open := filepath.Join(home, permlog.Dir, ".open")
			if err := os.MkdirAll(open, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(open, "1"), fmt.Appendf(nil, ask, spec.Name), 0o600); err != nil {
				t.Fatal(err)
			}

			// The recorded PATHEXT and SystemRoot are this process's; a real host takes them from Windows' fresh block.
			env := maps.Clone(spec.Env)
			childenv.Delete(env, spec.Unset...)
			childenv.Set(env, "ADMIRAL_PANE", "%1")
			childenv.Set(env, "ADMIRAL_SESSION_HOST", noSessionHost)
			var environ []string
			for k, v := range env {
				environ = append(environ, k+"="+v)
			}
			which := exec.Command(path, "-NoProfile", "-Command", "(Get-Command admiral).Source")
			which.Env = environ
			source, err := which.Output()
			want := launcher.AdmiralBinary("windows", home)
			if err != nil {
				t.Fatalf("Get-Command admiral: %v", err)
			}
			// By file, since PowerShell may spell a short temp path in its long form.
			found, foundErr := os.Stat(strings.TrimSpace(string(source)))
			own, ownErr := os.Stat(want)
			if foundErr != nil || ownErr != nil || !os.SameFile(found, own) {
				t.Fatalf("admiral resolves to %q (%v, %v), want %q", source, foundErr, ownErr, want)
			}

			cmd := exec.Command(path, "-NoProfile", "-Command", hookCommandOf(t, spec.Argv, "UserPromptSubmit"))
			cmd.Env = environ
			cmd.Stdin = strings.NewReader(`{"session_id":"s1","hook_event_name":"UserPromptSubmit","prompt":"go on"}`)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("the hook did not exit 0: %v\n%s", err, stderr.String())
			}
			if got := stderr.String(); noHostLines(got) != 1 {
				t.Errorf("stderr = %q, want one line saying the session host was not reached", got)
			}
			records, err := permlog.Read(home, spec.Name)
			if err != nil || len(records) != 1 || records[0].Answer != permlog.Deny {
				t.Errorf("permission log = %+v (%v), want the open prompt answered, which takes the payload on stdin", records, err)
			}
		})
	}
}
