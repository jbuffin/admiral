package sessionhost

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAWriteToAHungServerEndsByItsDeadline(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, err := os.MkdirTemp("/tmp", "hw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "hung.sock")
	// Never accepting leaves the client's descriptors in flight, as a stopped tmux server does.
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	const deadline = 600 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	started := time.Now()
	err = OpenAt(tmux, sock).SetPaneBatches(ctx, []PaneBatch{{Pane: "%0", Options: []Option{{Name: "state", Value: "idle"}}}})
	took := time.Since(started)
	if err == nil {
		t.Error("a write nothing answered succeeded")
	}
	if limit := deadline + 400*time.Millisecond; took > limit {
		t.Errorf("the write returned after %v, want within %v of a %v deadline", took, limit, deadline)
	}
}
