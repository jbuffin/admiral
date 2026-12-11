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
)

// A hung tmux must read as an error, never as a session with no crew.
func TestACrewReadOfAHungTmuxFailsAtItsDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	running, tmux := filepath.Join(dir, "running"), filepath.Join(dir, "tmux")
	if err := syscall.Mkfifo(running, 0o600); err != nil {
		t.Fatal(err)
	}
	// Opening the fifo blocks until the test reads it; exec leaves one process, which the kill ends.
	script := "#!/bin/sh\n: >'" + running + "'\nexec tail -f /dev/null\n"
	if err := os.WriteFile(tmux, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var crew []Crew
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		crew, err = readCrewWithin(time.Second)(ctx, tmux, "/s", "ship")
	}()
	if _, rerr := os.ReadFile(running); rerr != nil {
		t.Fatal(rerr)
	}
	cancel()
	<-done
	if !errors.Is(err, context.Canceled) || crew != nil {
		t.Errorf("crew %+v, err %v; want no crew and the context's error", crew, err)
	}
}
