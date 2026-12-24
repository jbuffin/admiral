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
	// Held read-write, so the script's open never waits; closing it gives the child its end of file.
	w, err := os.OpenFile(hold, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	tmux := filepath.Join(dir, "tmux")
	testexe.Write(t, tmux, "#!/bin/sh\nexec 3<'"+hold+"'\ncat <&3 &\nexit 0\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err = OpenAt(tmux, filepath.Join(dir, "s.sock")).SetPaneBatches(ctx, []PaneBatch{{Pane: "%0", Options: []Option{{Name: "state", Value: "idle"}}}})
	if err != nil {
		t.Errorf("a write whose client exited successfully = %v, want no error", err)
	}
}
