package sessionhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// A tmux server can still hold a client's output just after the client exits.
func TestAWriteWhoseClientSucceededIsNotFailedByAHeldPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hold := filepath.Join(dir, "hold")
	if err := mkfifo(hold, 0o600); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no fifo here:", err)
	} else if err != nil {
		t.Fatal(err)
	}
	tmux := filepath.Join(dir, "tmux")
	testexe.Write(t, tmux, "#!/bin/sh\ncat '"+hold+"' &\nexit 0\n")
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
