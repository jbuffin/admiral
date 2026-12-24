//go:build !windows

package sessionhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// A hung tmux must read as an error, never as a session with no crew.
func TestACrewReadOfAHungTmuxFailsAtItsDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	running, tmux := filepath.Join(dir, "running"), filepath.Join(dir, "tmux")
	if err := syscall.Mkfifo(running, 0o600); err != nil {
		t.Fatal(err)
	}
	// Held read-write: macOS can leave a reader asleep in open after a writer has come and gone.
	ran, oerr := os.OpenFile(running, os.O_RDWR, 0)
	if oerr != nil {
		t.Fatal(oerr)
	}
	defer func() { _ = ran.Close() }()
	// exec leaves one process, which the kill ends.
	script := "#!/bin/sh\necho >'" + running + "'\nexec tail -f /dev/null\n"
	testexe.Write(t, tmux, script)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var crew []Crew
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		crew, err = readCrewWithin(time.Second)(ctx, tmux, "/s", "ship")
	}()
	started := make(chan error, 1)
	go func() {
		_, rerr := ran.Read(make([]byte, 1))
		started <- rerr
	}()
	select {
	case rerr := <-started:
		if rerr != nil {
			t.Fatal(rerr)
		}
	case <-done:
		t.Fatalf("the read returned before tmux ran: crew %+v, err %v", crew, err)
	}
	cancel()
	<-done
	if !errors.Is(err, context.Canceled) || crew != nil {
		t.Errorf("crew %+v, err %v; want no crew and the context's error", crew, err)
	}
}
