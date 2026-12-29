package sessionhost

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// A ship's directory and arguments reach the harness as written, though tmux
// format-expands -c and reads a trailing ; as a command separator.
func TestStartSessionPassesDirAndArgsLiterally(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	tmp, sock := tmuxRig(t, tmux)
	dir := filepath.Join(tmp, "fmt#{pane_id}x")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "out")
	args := []string{`end;`, `end\;`, `;`}
	script := `pwd > "$0.tmp"; for a in "$@"; do printf '%s\n' "$a"; done >> "$0.tmp"; mv "$0.tmp" "$0"`
	s := NewServer(tmux, sock)
	if err := s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: append([]string{"/bin/sh", "-c", script, out}, args...), Anchor: true}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var (
		got []byte
		err error
	)
	for got, err = os.ReadFile(out); err != nil; got, err = os.ReadFile(out) {
		if time.Now().After(deadline) {
			t.Fatal("the harness never ran")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if want := strings.Join(append([]string{dir}, args...), "\n") + "\n"; string(got) != want {
		t.Errorf("the harness saw\n%s\nwant\n%s", got, want)
	}

	var limit *LimitError
	err = s.StartSession(SessionSpec{Name: "huge", Dir: dir, Env: map[string]string{"HUGE": strings.Repeat("x", MaxMessage)}, Argv: []string{"true"}})
	if !errors.As(err, &limit) {
		t.Errorf("an environment value over tmux's message size = %v, want a LimitError", err)
	}
	if rows, _ := s.SessionRows(); len(rows) != 1 {
		t.Errorf("sessions after the refusal = %v, want only the first ship", rows)
	}
}

// tmux's server takes at most 1000 arguments in one message, and each variable is a command of its own.
func TestStartSessionCarriesAnEnvironmentOfManyShortVariables(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	tmp, sock := tmuxRig(t, tmux)
	env := map[string]string{}
	for i := range 400 {
		env[fmt.Sprintf("SHORT_%03d", i)] = "v" + strconv.Itoa(i)
	}
	out := filepath.Join(tmp, "out")
	script := `printf '%s %s\n' "$SHORT_000" "$SHORT_399" > "$0.tmp"; mv "$0.tmp" "$0"`
	if err := NewServer(tmux, sock).StartSession(SessionSpec{Name: "ship", Dir: tmp, Env: env, Argv: []string{"/bin/sh", "-c", script, out}, Anchor: true}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var (
		got []byte
		err error
	)
	for got, err = os.ReadFile(out); err != nil; got, err = os.ReadFile(out) {
		if time.Now().After(deadline) {
			t.Fatal("the harness never ran")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if string(got) != "v0 v399\n" {
		t.Errorf("the harness saw %q, want the first and last variables", got)
	}
}

// macOS sometimes fails to open a pty for a new pane under load; a launch tries again rather than failing the ship.
func TestALaunchOutlastsTmuxFailingToOpenAPtyOnce(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	tmp, sock := tmuxRig(t, tmux)
	// The first respawn of each pane fails the way tmux reports macOS's ENXIO; every other call is the real tmux.
	flaky := filepath.Join(tmp, "flaky-tmux")
	script := `#!/bin/sh
case " $* " in
*" respawn-pane "*)
	mark="` + tmp + `/failed-$(printf '%s' "$*" | cksum | cut -d' ' -f1)"
	if [ ! -e "$mark" ]; then : > "$mark"; echo "respawn pane failed: fork failed: Device not configured" >&2; exit 1; fi;;
esac
exec ` + tmux + ` "$@"
`
	testexe.Write(t, flaky, script)
	s := NewServer(flaky, sock)
	ran := func(name string) string { return filepath.Join(tmp, name) }
	touch := func(name string) []string { return []string{"/bin/sh", "-c", `: > "$0"`, ran(name)} }
	if err := s.StartSession(SessionSpec{Name: "ship", Dir: tmp, Argv: touch("ship"), Anchor: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if err := s.StartCrew(CrewSpec{Session: "ship", Name: "scout", Harness: "claude", Dir: tmp, Command: touch("scout")}); err != nil {
		t.Fatalf("StartCrew: %v", err)
	}
	for _, name := range []string{"ship", "scout"} {
		deadline := time.Now().Add(10 * time.Second)
		for _, err := os.Stat(ran(name)); err != nil; _, err = os.Stat(ran(name)) {
			if time.Now().After(deadline) {
				t.Fatalf("the %s harness never ran", name)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// wrapperRig is a real tmux on a private socket, reached through a wrapper script the test writes.
func wrapperRig(t *testing.T, wrapper func(tmux string) string) (Server, string) {
	t.Helper()
	tmux := needTmux(t)
	tmp := tmuxtest.Dir(t, "sh")
	sock := filepath.Join(tmp, "tmux.sock")
	t.Setenv("TMUX_TMPDIR", tmp)
	bin := filepath.Join(tmp, "wrapped-tmux")
	testexe.Write(t, bin, wrapper(tmux))
	return NewServer(bin, sock), sock
}

// The wrapper kills the placeholder after new-session and holds the next call until its pane is dead or gone, the worst case of a placeholder that exits at once.
func TestASessionWhosePlaceholderExitsAtOnceIsStillLaunchable(t *testing.T) {
	s, _ := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" new-session "*) exec ` + tmux + ` "$@";;
esac
mkdir "$(dirname "$0")/held" 2>/dev/null || exec ` + tmux + ` "$@"
sock=; prev=
for a in "$@"; do [ "$prev" = -S ] && sock=$a; prev=$a; done
kill $(` + tmux + ` -S "$sock" list-panes -t '=ship:' -F '#{pane_pid}')
while dead=$(` + tmux + ` -S "$sock" list-panes -t '=ship:' -F '#{pane_dead}' 2>/dev/null) && [ "$dead" = 0 ]; do sleep 0.01; done
exec ` + tmux + ` "$@"
`
	})
	tmp := t.TempDir()
	if err := s.StartSession(SessionSpec{Name: "ship", Dir: tmp, Argv: []string{"/bin/cat"}}); err != nil {
		t.Fatalf("StartSession after the placeholder exited: %v", err)
	}
	if rows, _ := s.SessionRows(); len(rows) != 1 {
		t.Errorf("sessions = %v, want the ship's", rows)
	}
	if got, err := s.run(call{args: []string{"show-options", "-pqv", "-t", "=ship:", "remain-on-exit"}}); err != nil || strings.TrimSpace(got) != "" {
		t.Errorf("remain-on-exit on a ship that is not anchored = %q, %v, want it unset again", got, err)
	}
	if got, err := s.run(call{args: []string{"display-message", "-p", "-t", "=ship:", "#{history_size}"}}); err != nil || strings.TrimSpace(got) != "0" {
		t.Errorf("history of a ship just launched = %q lines, %v, want none of its first program's", got, err)
	}
}

// failedCreate launches "ship" beside a session "other", through a tmux that makes the session and fails the call as
// tmux did: the error first, the pane id after it. arms are further cases of the wrapper.
func failedCreate(t *testing.T, arms string) (Server, error) {
	t.Helper()
	s, sock := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" new-session "*) id=$(` + tmux + ` "$@") || exit
echo "no such pane: =ship:" >&2; echo "$id"; exit 1;;
` + arms + `
esac
exec ` + tmux + ` "$@"
`
	})
	// Another session keeps the server up and holds pane %0.
	other := NewServer(needTmux(t), sock)
	if _, err := other.run(call{args: []string{"new-session", "-d", "-s", "other", "--", "/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	err := s.StartSession(SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
	if err == nil {
		t.Fatal("StartSession succeeded, want the create's failure")
	}
	if rows, _ := s.SessionRows(); len(rows) != 1 || rows[0][0] != "other" {
		t.Errorf("sessions = %v, want only the other one", rows)
	}
	return s, err
}

func TestAFailedCreateNamesWhatTmuxSawAndEndsOnlyItsOwnSession(t *testing.T) {
	_, err := failedCreate(t, "")
	for _, want := range []string{"tmux could not create the ship's session:", "no such pane: =ship:", "sessions: other ship", "pane_dead=0", "panes: ship $1 @1 %1 active=1 dead=0 pid="} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestAFailedCreateEndsItsSessionWhenTheNameFindsNothing(t *testing.T) {
	// Every later call that looks "ship" up by name answers as tmux does for a session it cannot find.
	_, err := failedCreate(t, `*" display-message -p -t =ship: "*) echo "pane_dead= pane_dead_status="; exit 0;;
*" -t =ship"*) echo "can't find session: ship" >&2; exit 1;;`)
	for _, want := range []string{"sessions: other ship", "not found by name", "panes: ship $1 @1 %1 "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// The wrapper swaps the server after the create, so the pane id it printed names another session.
func TestAFailedCreateSparesASessionThatTookItsPaneID(t *testing.T) {
	s, _ := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" new-session "*) id=$(` + tmux + ` "$@") || exit
sock="$(dirname "$0")/tmux.sock"
` + tmux + ` -S "$sock" kill-server && rm -f "$sock" && ` + tmux + ` -f /dev/null -S "$sock" new-session -d -s bystander -- /bin/cat || exit
echo "no such pane: =ship:" >&2; echo "$id"; exit 1;;
esac
exec ` + tmux + ` "$@"
`
	})
	if err := s.StartSession(SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{"/bin/cat"}}); err == nil {
		t.Fatal("StartSession succeeded, want the create's failure")
	}
	if rows, _ := s.SessionRows(); len(rows) != 1 || rows[0][0] != "bystander" {
		t.Errorf("sessions = %v, want the bystander alive", rows)
	}
}

// A chained command that fails after new-session made the terminal must not leave it for the next setup to attach to.
func TestAFailedDetachedCreateEndsItsSession(t *testing.T) {
	s, sock := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" new-session "*) id=$(` + tmux + ` "$@") || exit
echo "no such pane: =setup:" >&2; echo "$id"; exit 1;;
esac
exec ` + tmux + ` "$@"
`
	})
	other := NewServer(needTmux(t), sock)
	if _, err := other.run(call{args: []string{"new-session", "-d", "-s", "other", "--", "/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartDetached(SetupName, 80, 24, nil, []string{"/bin/cat"}); err == nil {
		t.Fatal("StartDetached succeeded, want the create's failure")
	}
	if rows, _ := s.SessionRows(); len(rows) != 1 || rows[0][0] != "other" {
		t.Errorf("sessions = %v, want only the other one", rows)
	}
}

func TestAFailedCreateLeavesTheSessionThatHoldsTheName(t *testing.T) {
	s, _ := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
exec ` + tmux + ` "$@"
`
	})
	spec := SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}
	if err := s.StartSession(spec); err != nil {
		t.Fatal(err)
	}
	pid := []string{"display-message", "-p", "-t", "=ship:", "#{pane_id} #{pane_pid}"}
	before, err := s.run(call{args: pid})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession(spec); err == nil || !strings.Contains(err.Error(), "duplicate session") {
		t.Fatalf("StartSession over a taken name = %v, want tmux's duplicate session", err)
	}
	if after, err := s.run(call{args: pid}); err != nil || after != before {
		t.Errorf("the first session's pane = %q, %v, want %q untouched", after, err, before)
	}
}

func TestAFailedStartNamesWhatTmuxSawOfTheSession(t *testing.T) {
	s, _ := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" history-limit "*) echo "no such session: =ship:" >&2; exit 1;;
esac
exec ` + tmux + ` "$@"
`
	})
	err := s.StartSession(SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
	if err == nil {
		t.Fatal("StartSession succeeded, want the batch's failure")
	}
	for _, want := range []string{"tmux could not start the ship:", "no such session: =ship:", "sessions: ship"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	// The first program may have been ended by now, and tmux may or may not have noticed.
	if !regexp.MustCompile(`pane_dead=[01] pane_dead_status=`).MatchString(err.Error()) {
		t.Errorf("error %q does not say what tmux saw of the pane", err)
	}
}

// namelessTmux drops the name from new-session, as tmux does when its format time limit is up while it expands -s.
// The first times creates are nameless, and refused answers them as tmux 3.4 does. guard "0" stands in for a kill in a
// create's call whose check ran out of time.
func namelessTmux(t *testing.T, times int, refused bool, guard string, others []string) Server {
	t.Helper()
	s, sock := wrapperRig(t, func(tmux string) string {
		return `#!/bin/sh
case " $* " in
*" if-shell "*" new-session "*)
	if [ -n "` + guard + `" ]; then
		for a do
			shift
			case $a in "#{?#{pane_id},"*) a="` + guard + `";; esac
			set -- "$@" "$a"
		done
	fi;;
esac
case " $* " in
*" new-session "*)
	made="$(dirname "$0")/nameless"
	if [ "$(cat "$made" 2>/dev/null | wc -l)" -lt ` + strconv.Itoa(times) + ` ]; then
		echo >> "$made"
		if ` + strconv.FormatBool(refused) + `; then echo "invalid session: " >&2; exit 1; fi
		prev=
		for a do
			shift
			if [ "$prev" = -s ]; then set -- "$@" ""; else set -- "$@" "$a"; fi
			prev=$a
		done
	fi;;
esac
exec ` + tmux + ` "$@"
`
	})
	for _, name := range others {
		if _, err := NewServer(needTmux(t), sock).run(call{args: []string{"new-session", "-d", "-s", name, "--", "/bin/cat"}}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

var namelessStarts = []struct {
	name, session string
	start         func(s Server, dir string) error
}{
	{"StartSession", "ship", func(s Server, dir string) error {
		return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: []string{"/bin/cat"}, Anchor: true})
	}},
	{"StartDetached", SetupName, func(s Server, _ string) error {
		return s.StartDetached(SetupName, 80, 24, nil, []string{"/bin/cat"})
	}},
}

func namesOnServer(t *testing.T, s Server) []string {
	t.Helper()
	rows, err := s.SessionRows()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r[0])
	}
	slices.Sort(got)
	return got
}

func TestANamelessSessionIsMadeAgainOnce(t *testing.T) {
	servers := []struct {
		on     string
		others []string
	}{
		{"beside another session", []string{"other"}},
		{"on a server of its own", nil},
	}
	answers := []struct {
		as      string
		refused bool
	}{
		{"", false},
		{" and refused as tmux 3.4 does", true},
	}
	for _, c := range namelessStarts {
		for _, sv := range servers {
			for _, an := range answers {
				t.Run(c.name+" succeeds when only the first create is nameless "+sv.on+an.as, func(t *testing.T) {
					s := namelessTmux(t, 1, an.refused, "", sv.others)
					if err := c.start(s, t.TempDir()); err != nil {
						t.Fatal(err)
					}
					want := append([]string{c.session}, sv.others...)
					slices.Sort(want)
					if got := namesOnServer(t, s); !slices.Equal(got, want) {
						t.Errorf("sessions = %q, want %q", got, want)
					}
				})
				t.Run(c.name+" fails and leaves nothing when every create is nameless "+sv.on+an.as, func(t *testing.T) {
					s := namelessTmux(t, 100, an.refused, "", sv.others)
					err := c.start(s, t.TempDir())
					// tmux 3.8 takes the empty name and fails after it; 3.4 refuses it.
					if err == nil || !strings.Contains(err.Error(), "no such pane") && !strings.Contains(err.Error(), "invalid session") {
						t.Errorf("start = %v, want the create's failure", err)
					}
					if got := namesOnServer(t, s); !slices.Equal(got, sv.others) {
						t.Errorf("sessions = %q, want %q", got, sv.others)
					}
				})
			}
		}
	}
}

// The listener plays a server that exits for want of a session, as the one a refused create started does under tmux 3.4:
// it still takes the dial that asks whether a server is there, and is gone by the time the create reaches it.
func TestAStartThatMeetsAServerOnItsWayOutStillMakesTheSession(t *testing.T) {
	for _, c := range []struct {
		name        string
		takesClient bool
	}{
		{"gone before the create connects", false},
		{"gone after it took the create's connection", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			takes := 2 // the dials made before the refused create and before the one made again
			hold := `mkdir "$d/refused" 2>/dev/null && { echo "invalid session: " >&2; exit 1; }
	mkdir "$d/held" 2>/dev/null && read -r _ < "$d/gone"`
			if c.takesClient {
				takes++
				hold = `mkdir "$d/refused" 2>/dev/null && { echo "invalid session: " >&2; exit 1; }`
			}
			s, sock := wrapperRig(t, func(tmux string) string {
				return `#!/bin/sh
d=$(dirname "$0")
case " $* " in
*" new-session "*)
	` + hold + `;;
esac
exec ` + tmux + ` "$@"
`
			})
			gone := filepath.Join(filepath.Dir(sock), "gone")
			if err := mkfifo(gone, 0o600); err != nil {
				t.Fatal(err)
			}
			release := holdFIFO(t, gone)
			l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			l.SetUnlinkOnClose(false)
			t.Cleanup(func() { _ = l.Close() })
			go func() {
				for n := 1; n <= takes; n++ {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					if c.takesClient && n == takes {
						_, _ = conn.Read(make([]byte, 1))
						_ = l.Close()
					}
					_ = conn.Close()
				}
				_ = l.Close()
				_, _ = release.WriteString("\n")
			}()

			if err := s.StartSession(SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
				t.Fatal(err)
			}
			if got := namesOnServer(t, s); !slices.Equal(got, []string{"ship"}) {
				t.Errorf("sessions = %q, want the ship's", got)
			}
		})
	}
}

func TestANamelessSessionTheRetryDidNotEndIsStillEnded(t *testing.T) {
	for _, c := range namelessStarts {
		t.Run(c.name+" succeeds when the second create is named", func(t *testing.T) {
			s := namelessTmux(t, 1, false, "0", []string{"other"})
			if err := c.start(s, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			want := []string{"other", c.session}
			slices.Sort(want)
			if got := namesOnServer(t, s); !slices.Equal(got, want) {
				t.Errorf("sessions = %q, want %q", got, want)
			}
		})
		t.Run(c.name+" fails and leaves nothing when the second create is nameless", func(t *testing.T) {
			s := namelessTmux(t, 100, false, "0", []string{"other"})
			if err := c.start(s, t.TempDir()); err == nil {
				t.Error("start succeeded, want the second create's failure")
			}
			if got := namesOnServer(t, s); !slices.Equal(got, []string{"other"}) {
				t.Errorf("sessions = %q, want only the other one", got)
			}
		})
	}
}
