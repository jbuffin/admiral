package sessionhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A pane opened while another pty is closing can hang tmux, so the first program is gone before its respawn.
func TestAPanesFirstProgramHasExitedBeforeItsRespawn(t *testing.T) {
	// Longer than one message holds beside the launch's options, so the respawn goes in a call of its own.
	long := strings.Repeat("x", 12000)
	cases := map[string]struct {
		session, window string
		keptAfter       string
		launch          func(s Server, dir string, argv []string) error
	}{
		"a ship": {"ship", "", "on", func(s Server, dir string, argv []string) error {
			return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: argv, Anchor: true})
		}},
		"a ship that is not anchored, respawned in a call of its own": {"ship", "", "", func(s Server, dir string, argv []string) error {
			return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: append(argv, long)})
		}},
		"a crew boat": {"ship", "boat", "on", func(s Server, dir string, argv []string) error {
			return s.StartCrew(CrewSpec{Session: "ship", Name: "boat", Harness: "claude", Dir: dir, Command: argv})
		}},
		"a setup terminal": {"setup", "", "", func(s Server, _ string, argv []string) error {
			return s.StartDetached("setup", 80, 24, nil, argv)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Notes the first program's pid at the create, then its state and the pane's as the respawn arrives.
			s, sock := wrapperRig(t, func(tmux string) string {
				return `#!/bin/sh
dir=$(dirname "$0")
tmux() { '` + tmux + `' -S "$dir/tmux.sock" "$@"; }
case " $* " in
*" new-session "*|*" new-window "*)
	out=$('` + tmux + `' "$@"); code=$?
	printf '%s\n' "$out"
	for word in $out; do case $word in %*) echo "${word%;}" > "$dir/pane";; esac; done
	tmux display-message -p -t "$(cat "$dir/pane")" '#{pane_pid}' > "$dir/pid"
	exit $code;;
*" respawn-pane "*)
	pid=$(cat "$dir/pid")
	{
		echo "pid=$pid"
		echo "stat=$(ps -o stat= -p "$pid" | tr -d ' ')"
		echo "remain-on-exit=$(tmux show-options -pAqv -t "$(cat "$dir/pane")" remain-on-exit)"
	} > "$dir/respawn";;
esac
exec '` + tmux + `' "$@"
`
			})
			dir := filepath.Dir(sock)
			if c.window != "" {
				if err := NewServer(needTmux(t), sock).StartSession(SessionSpec{Name: c.session, Dir: dir, Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
					t.Fatal(err)
				}
			}
			ran := filepath.Join(dir, "ran")
			if err := mkfifo(ran, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := c.launch(s, dir, []string{"/bin/sh", "-c", `echo ran > "$0"; exec cat`, ran}); err != nil {
				t.Fatal(err)
			}

			noted, err := os.ReadFile(filepath.Join(dir, "respawn"))
			if err != nil {
				t.Fatalf("no respawn reached tmux: %v", err)
			}
			at := map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(noted)), "\n") {
				k, v, _ := strings.Cut(line, "=")
				at[k] = v
			}
			if at["pid"] == "" || strings.Trim(at["pid"], "0123456789") != "" {
				t.Fatalf("the first program's pid = %q, want a number", at["pid"])
			}
			// A zombie holds no pty, and tmux 3.4 may leave one.
			if stat := at["stat"]; stat != "" && !strings.HasPrefix(stat, "Z") {
				t.Errorf("the first program was still in state %q as its respawn arrived, want it exited", stat)
			}
			if got := at["remain-on-exit"]; got != "on" {
				t.Errorf("remain-on-exit as the respawn arrived = %q, want on so the pane outlives its first program", got)
			}

			// Blocks until the launched program opens the fifo to write.
			if got, err := os.ReadFile(ran); err != nil || string(got) != "ran\n" {
				t.Fatalf("the launched program wrote %q, %v", got, err)
			}
			target := "=" + c.session + ":" + c.window
			got, err := s.run(call{args: []string{"show-options", "-pAqv", "-t", target, "remain-on-exit"}})
			if err != nil {
				t.Fatalf("remain-on-exit after the launch: %v: %s", err, got)
			}
			if got := strings.TrimSpace(got); (got == "on") != (c.keptAfter == "on") {
				t.Errorf("remain-on-exit after the launch = %q, want kept = %v", got, c.keptAfter == "on")
			}
		})
	}
}
