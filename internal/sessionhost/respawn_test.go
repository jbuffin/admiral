package sessionhost

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A pane opened while another pty is closing can hang tmux, so the first program is gone before its respawn.
func TestAPanesFirstProgramHasExitedBeforeItsRespawn(t *testing.T) {
	// Longer than one message holds beside the launch's options, so the respawn goes in a call of its own.
	long := strings.Repeat("x", 12000)
	many := slices.Repeat([]string{"a"}, 940)
	// So many that the respawn fits a tmux call only on its own.
	most := slices.Repeat([]string{"a"}, 971)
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
		// More arguments than one tmux call is split at.
		"a crew boat with 940 arguments": {"ship", "boat", "on", func(s Server, dir string, argv []string) error {
			return s.StartCrew(CrewSpec{Session: "ship", Name: "boat", Harness: "claude", Dir: dir, Command: append(argv, many...)})
		}},
		"a crew boat whose respawn fills a call": {"ship", "boat", "on", func(s Server, dir string, argv []string) error {
			return s.StartCrew(CrewSpec{Session: "ship", Name: "boat", Harness: "claude", Dir: dir, Command: append(argv, most...)})
		}},
		"a ship whose respawn fills a call": {"ship", "", "", func(s Server, dir string, argv []string) error {
			return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: append(argv, most...), Options: [][2]string{{"name", "Ship"}}})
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
			held := holdFIFO(t, ran)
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

			// Blocks until the launched program writes to the fifo.
			if got, err := bufio.NewReader(held).ReadString('\n'); err != nil || got != "ran\n" {
				t.Fatalf("the launched program wrote %q, %v", got, err)
			}
			if c.window != "" {
				if crew, err := ReadCrew(needTmux(t), sock, c.session); err != nil || len(crew) != 1 || crew[0].Name != c.window {
					t.Errorf("crew after the launch = %v, %v, want the boat by its name", crew, err)
				}
			}
			target := "=" + c.session + ":" + c.window
			if name == "a ship whose respawn fills a call" {
				if got, err := s.run(call{args: []string{"show-options", "-qv", "-t", target, Prefix + "name"}}); err != nil || strings.TrimSpace(got) != "Ship" {
					t.Errorf("the ship's name after the launch = %q, %v, want Ship", got, err)
				}
			}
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

// Every read between two tmux calls of a launch finds the ship as it was, and no boat that reads as anchored.
func TestAHalfMadeLaunchLeavesItsSessionReadable(t *testing.T) {
	long := strings.Repeat("x", 12000)
	cases := map[string]struct{ boat, noPty bool }{
		"a crew boat": {boat: true},
		"a ship":      {},
		"a crew boat whose respawn opened no pty": {boat: true, noPty: true},
		"a ship whose respawn opened no pty":      {noPty: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			boat := c.boat
			// Holds the respawn, so the test reads what every call before it left.
			s, sock := wrapperRig(t, func(tmux string) string {
				return `#!/bin/sh
dir=$(dirname "$0")
case " $* " in
*" respawn-pane "*)
	if [ -s "$dir/fail" ]; then
		: > "$dir/fail"
		# Only the respawn fails: the commands before it in this call run, as when tmux opens no pty.
		n=$#; in=; prev=
		while [ $n -gt 0 ]; do
			a=$1; shift
			[ "$a" = respawn-pane ] && in=1
			[ -n "$in" ] && [ "$prev" = -t ] && a=%999 && in=
			set -- "$@" "$a"; prev=$a; n=$((n-1))
		done
		'` + tmux + `' "$@" >/dev/null 2>&1
		echo '` + noPty + `'; exit 1
	fi
	echo > "$dir/arrived"; read _ < "$dir/release";;
esac
exec '` + tmux + `' "$@"
`
			})
			dir := filepath.Dir(sock)
			arrived, release := filepath.Join(dir, "arrived"), filepath.Join(dir, "release")
			for _, p := range []string{arrived, release} {
				if err := mkfifo(p, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// Held open both ways, so neither this write nor the wrapper's open blocks.
			gate, err := os.OpenFile(release, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			if c.noPty {
				if err := os.WriteFile(filepath.Join(dir, "fail"), []byte("once"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			plain := NewServer(needTmux(t), sock)
			launch := func() error {
				return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: []string{"/bin/cat", "-", long},
					Options: [][2]string{{"name", "Ship"}, {"harness", "claude"}, {"dir", dir}}})
			}
			if boat {
				if err := plain.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: []string{"/bin/cat"}, Anchor: true,
					Options: [][2]string{{"name", "Ship"}, {"harness", "claude"}, {"dir", dir}}}); err != nil {
					t.Fatal(err)
				}
				launch = func() error {
					return s.StartCrew(CrewSpec{Session: "ship", Name: "boat", Harness: "codex", Dir: t.TempDir(),
						Command: []string{"/bin/cat", "-", long}})
				}
			}
			respawn := holdFIFO(t, arrived)
			done := make(chan error, 1)
			go func() { done <- launch() }()
			held := make(chan struct{})
			go func() {
				_, _ = bufio.NewReader(respawn).ReadString('\n')
				close(held)
			}()
			select {
			case <-held:
			case err := <-done:
				t.Fatalf("the launch ended before its respawn: %v", err)
			}
			released := false
			defer func() {
				if !released {
					_, _ = gate.WriteString("\n")
					<-done
				}
				_ = gate.Close()
			}()

			sess, err := serverOps{srv: plain}.ReadSession(context.Background(), "ship")
			if err != nil {
				t.Fatalf("the ship cannot be read while its launch is half made: %v", err)
			}
			if sess.IsShip() != boat {
				t.Errorf("a ship = %v while its launch is half made, want %v", sess.IsShip(), boat)
			}
			if crew, err := ReadCrew(plain.tmux, sock, "ship"); err != nil || len(crew) != 0 {
				t.Errorf("crew while the launch is half made = %v, %v, want none", crew, err)
			}

			released = true
			if _, err := gate.WriteString("\n"); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if crew, err := ReadCrew(plain.tmux, sock, "ship"); err != nil || (len(crew) == 1) != boat {
				t.Errorf("crew after the launch = %v, %v", crew, err)
			}
		})
	}
}

// Held read-write before any writer starts: macOS can leave a reader asleep in open after a writer has come and gone.
func holdFIFO(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}
