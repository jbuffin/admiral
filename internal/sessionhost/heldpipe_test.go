package sessionhost

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A tmux server can still hold a client's output just after the client exits.
func TestAWriteWhoseClientSucceededIsNotFailedByAHeldPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hold := filepath.Join(dir, "hold")
	if err := syscall.Mkfifo(hold, 0o600); err != nil {
		t.Fatal(err)
	}
	tmux := filepath.Join(dir, "tmux")
	if err := os.WriteFile(tmux, []byte("#!/bin/sh\ncat '"+hold+"' &\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Opening the other end lets the child that holds the pipe reach its end of file.
		if f, err := os.OpenFile(hold, os.O_WRONLY, 0); err == nil {
			_ = f.Close()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := OpenAt(tmux, filepath.Join(dir, "s.sock")).SetPaneBatches(ctx, []PaneBatch{{Pane: "%0", Options: []Option{{Name: "state", Value: "idle"}}}})
	if err != nil {
		t.Errorf("a write whose client exited successfully = %v, want no error", err)
	}
}
