package tmuxtest

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/procexit"
)

// respawnBound bounds a failure, never a passing run.
const respawnBound = 10 * time.Second

// Respawn ends the pane's program, then respawns it as command: a respawn that kills the program can hang the tmux server.
func Respawn(t testing.TB, tmux, sock, target string, command ...string) {
	t.Helper()
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(tmux, append([]string{"-S", sock}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	kept := run("show-options", "-pqv", "-t", target, "remain-on-exit")
	run("set-option", "-p", "-t", target, "remain-on-exit", "on")
	dead, pid, _ := strings.Cut(run("display-message", "-p", "-t", target, "#{pane_dead} #{pane_pid}"), " ")
	if dead != "1" {
		n, err := strconv.Atoi(pid)
		if err != nil {
			t.Fatalf("pane %s: dead %q, pid %q", target, dead, pid)
		}
		if err := procexit.End(n, respawnBound); err != nil {
			t.Fatal(err)
		}
	}
	restore := []string{"set-option", "-p", "-t", target, "remain-on-exit", kept}
	if kept == "" {
		restore = []string{"set-option", "-p", "-u", "-t", target, "remain-on-exit"}
	}
	run(append(append(restore, ";", "respawn-pane", "-k", "-t", target), command...)...)
}
