package e2e

import (
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// leashes are the directories with a leash on them, so an Admiral started under one is held by it.
var leashes sync.Map

// leash puts a leash on dir: if the test process dies before its cleanup runs (go test's -timeout, a ^C), the tmux
// servers under dir, and every Admiral started there, are killed rather than left running for good. Call it before
// registering the cleanup that kills dir's servers, so the leash is released only after they are gone.
func leash(t *testing.T, dir string) {
	t.Helper()
	l, err := tmuxtest.NewLeash(dir)
	if err != nil {
		t.Fatal(err)
	}
	leashes.Store(dir, true)
	t.Cleanup(func() {
		leashes.Delete(dir)
		l.Release()
	})
}

// holdAdmiral has the leash over home kill the Admiral cmd runs if the test process dies: an Admiral left running would
// start its tmux server again after the leash killed it.
func holdAdmiral(t *testing.T, home string, cmd *exec.Cmd) {
	t.Helper()
	for _, dir := range []string{home, filepath.Dir(home)} {
		if _, ok := leashes.Load(dir); ok {
			if err := tmuxtest.Hold(dir, cmd.Process.Pid, cmd.Args[0]); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}
