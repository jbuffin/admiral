package e2e

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAPaneIDOnTwoServersIsReadOnTheSessionsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := os.MkdirAll(filepath.Join(w.home, "tmux"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, fleet := range []string{"one", "two"} {
		if out, err := w.tmuxAt(w.fleetSock(fleet), "-f", "/dev/null", "new-session", "-d", "-s", fleet, "cat"); err != nil {
			t.Fatalf("start %s's server: %v\n%s", fleet, err, out)
		}
	}
	pane := w.mustTmux("display-message", "-p", "-t", "=two:", "#{pane_id}")
	if got := w.on("two").mustTmux("display-message", "-p", "-t", pane, "#{session_name}"); got != "two" {
		t.Errorf("pane %s read on session two's server is in %q, want two", pane, got)
	}
}

// homeSocks lists the sockets an Admiral at home may have a tmux server on: the station's, then one per fleet.
func homeSocks(home string) []string {
	fleets, _ := filepath.Glob(filepath.Join(home, "tmux", "*.sock"))
	return append([]string{filepath.Join(home, "tmux.sock")}, fleets...)
}

func killHomeTmux(home string) {
	for _, s := range homeSocks(home) {
		killTmux(s)
	}
}

// fleetSock is the socket a fleet with a plain key starts its ships and chat on.
func (w *world) fleetSock(fleet string) string { return filepath.Join(w.home, "tmux", fleet+".sock") }

// on is the world with every target read on the server that holds session, for a pane or window id that more than
// one server has.
func (w *world) on(session string) *world {
	c := *w
	c.pinned = w.sockFor("-t", "="+session)
	return &c
}

// sockFor is the socket of the server holding what args target, and the station's when no server does.
func (w *world) sockFor(args ...string) string {
	i := slices.Index(args, "-t")
	if i >= 0 && w.pinned != "" {
		return w.pinned
	}
	if i < 0 || i+1 >= len(args) {
		return w.sock()
	}
	target := args[i+1]
	name, _, _ := strings.Cut(strings.TrimPrefix(target, "="), ":")
	if name == "_admiral" {
		return w.sock()
	}
	var found []string
	for _, s := range homeSocks(w.home) {
		probe := []string{"has-session", "-t", "=" + name}
		// Every server numbers its own panes, so an id counts only where it belongs to neither hidden session.
		byID := strings.HasPrefix(target, "%") || strings.HasPrefix(target, "@")
		if byID {
			probe = []string{"display-message", "-p", "-t", target, "#{session_name}"}
		}
		out, err := w.tmuxAt(s, probe...)
		if err == nil && (!byID || (out != "" && out != "_admiral" && out != "_setup")) {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return w.sock()
	case 1:
		return found[0]
	}
	w.t.Fatalf("tmux target %s is on more than one server, so say which with on(session): %v", target, found)
	return ""
}

// everySock reports whether args name nothing and so mean every server of this world.
func everySock(args []string) bool {
	if len(args) == 0 || slices.Contains(args, "-t") {
		return false
	}
	switch args[0] {
	case "list-sessions", "list-clients", "kill-server":
		return true
	case "list-panes":
		return slices.Contains(args, "-a")
	}
	return false
}

// tmux runs the tmux binary against the server that holds the target; a command with no target that lists or kills
// runs on every server, and fails only when it fails on all of them.
func (w *world) tmux(args ...string) (string, error) {
	if !everySock(args) {
		return w.tmuxAt(w.sockFor(args...), args...)
	}
	var outs []string
	var errs []error
	socks := homeSocks(w.home)
	for _, s := range socks {
		out, err := w.tmuxAt(s, args...)
		if err != nil {
			errs = append(errs, errors.New(out))
			continue
		}
		if out != "" {
			outs = append(outs, out)
		}
	}
	if len(errs) == len(socks) {
		return "", errors.Join(errs...)
	}
	return strings.Join(outs, "\n"), nil
}

// tmuxAt runs tmux on one socket. -u keeps a tab in a format intact, as the server's own reads do: without it tmux
// can print "_".
func (w *world) tmuxAt(sock string, args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-u", "-S", sock}, args...)...)
	cmd.Env = w.baseEnv()
	out, err := cmd.CombinedOutput()
	return strings.TrimRight(string(out), "\n"), err
}
