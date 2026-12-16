package sessionhost

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A pane Admiral starts runs without tmux's own variables and reaches Admiral's server only by ADMIRAL_*.
func TestPanesAdmiralStartsHideTheServerFromTheProcess(t *testing.T) {
	tmux := needTmux(t)
	shared := t.TempDir()
	t.Setenv("TMUX_TMPDIR", shared)
	dump := `env > "$0.tmp"; mv "$0.tmp" "$0"; exec sleep 60`

	cases := []struct {
		name  string
		start func(s Server, out string) error
		// target names the pane the process runs in.
		target string
	}{
		{"StartSession", func(s Server, out string) error {
			return s.StartSession(SessionSpec{Name: "ship", Dir: filepath.Dir(out), Argv: []string{"/bin/sh", "-c", dump, out}, Anchor: true})
		}, "=ship:"},
		{"StartCrew", func(s Server, out string) error {
			if err := s.StartSession(SessionSpec{Name: "ship", Dir: filepath.Dir(out), Argv: []string{"sleep", "60"}, Anchor: true}); err != nil {
				return err
			}
			return s.StartCrew(CrewSpec{Session: "ship", Name: "scout", Harness: "claude", Dir: filepath.Dir(out), Command: []string{"/bin/sh", "-c", dump, out}})
		}, "=ship:scout"},
		{"StartDetached", func(s Server, out string) error {
			return s.StartDetached("setup", 80, 24, nil, []string{"/bin/sh", "-c", dump, out})
		}, "=setup:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmp, sock := tmuxRig(t, tmux)
			out := filepath.Join(tmp, "env.out")
			if err := c.start(NewServer(tmux, sock), out); err != nil {
				t.Fatal(err)
			}
			env := readPaneEnv(t, out)
			for _, k := range []string{"TMUX", "TMUX_PANE"} {
				if v, ok := env[k]; ok {
					t.Errorf("the pane's process has %s=%q, want it unset", k, v)
				}
			}
			if got := env["ADMIRAL_TMUX_SOCKET"]; got != sock {
				t.Errorf("ADMIRAL_TMUX_SOCKET = %q, want the server's socket %q", got, sock)
			}
			want, err := exec.Command(tmux, "-S", sock, "display-message", "-p", "-t", c.target, "#{pane_id}").Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := env["ADMIRAL_PANE"]; got == "" || got != strings.TrimSpace(string(want)) {
				t.Errorf("ADMIRAL_PANE = %q, want the pane's own id %q", got, strings.TrimSpace(string(want)))
			}
			got := env["TMUX_TMPDIR"]
			if got == "" || got == shared || got == tmp || got == filepath.Dir(sock) {
				t.Errorf("TMUX_TMPDIR = %q, want a private directory, not the shared %q or the socket's %q", got, shared, filepath.Dir(sock))
			}
		})
	}
}

func TestShipEntersItsDirectoryWhenTmuxServerCwdWasDeleted(t *testing.T) {
	tmux := needTmux(t)
	home, sock := tmuxRig(t, tmux)
	old := filepath.Join(home, "old")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", Internal, "tail", "-f", "/dev/null")
	cmd.Dir = old
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start tmux from old cwd: %v: %s", err, out)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "worktree")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(home, "cwd.out")
	argv := []string{"/bin/sh", "-c", `PWD_CHECK=$(/bin/pwd) env > "$0.tmp"; mv "$0.tmp" "$0"; exec sleep 60`, out}
	if err := NewServer(tmux, sock).StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: argv, Anchor: true}); err != nil {
		t.Fatal(err)
	}
	if got := readPaneEnv(t, out)["PWD_CHECK"]; got != dir {
		t.Errorf("ship cwd = %q, want %q", got, dir)
	}
}

var envLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

func readPaneEnv(t *testing.T, out string) map[string]string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(out); err == nil {
			env := map[string]string{}
			for _, line := range strings.Split(string(data), "\n") {
				if m := envLine.FindStringSubmatch(line); m != nil {
					env[m[1]] = m[2]
				}
			}
			return env
		}
		if time.Now().After(deadline) {
			t.Fatal("the pane's process never wrote its environment")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A dock's env can't undo a pane's isolation: tmux keeps the last -e for a key.
func TestADocksEnvDoesNotOverrideThePanesIsolation(t *testing.T) {
	tmux := needTmux(t)
	dock := map[string]string{"TMUX_TMPDIR": "/dock/tmp", "ADMIRAL_PANE": "%99", "ADMIRAL_TMUX_SOCKET": "/dock/sock", "ADMIRAL_SESSION_HOST": "tmux:/dock/tmux:/dock/sock"}
	dump := `env > "$0.tmp"; mv "$0.tmp" "$0"; exec sleep 60`
	for _, name := range []string{"StartCrew", "StartDetached"} {
		t.Run(name, func(t *testing.T) {
			tmp, sock := tmuxRig(t, tmux)
			out := filepath.Join(tmp, "env.out")
			s := NewServer(tmux, sock)
			var err error
			if name == "StartCrew" {
				if err = s.StartSession(SessionSpec{Name: "ship", Dir: tmp, Argv: []string{"sleep", "60"}, Anchor: true}); err != nil {
					t.Fatal(err)
				}
				err = s.StartCrew(CrewSpec{Session: "ship", Name: "scout", Harness: "claude", Dir: tmp, Env: dock, Command: []string{"/bin/sh", "-c", dump, out}})
			} else {
				var env []string
				for k, v := range dock {
					env = append(env, k+"="+v)
				}
				err = s.StartDetached("setup", 80, 24, env, []string{"/bin/sh", "-c", dump, out})
			}
			if err != nil {
				t.Fatal(err)
			}
			got := readPaneEnv(t, out)
			if got["ADMIRAL_TMUX_SOCKET"] != sock || got["ADMIRAL_PANE"] == "%99" || strings.HasPrefix(got["TMUX_TMPDIR"], "/dock") {
				t.Errorf("the dock's env won: %q %q %q", got["ADMIRAL_TMUX_SOCKET"], got["ADMIRAL_PANE"], got["TMUX_TMPDIR"])
			}
			if want := "tmux:" + tmux + ":" + sock; got["ADMIRAL_SESSION_HOST"] != want {
				t.Errorf("ADMIRAL_SESSION_HOST = %q, want the server's %q", got["ADMIRAL_SESSION_HOST"], want)
			}
		})
	}
}
