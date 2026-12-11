package sessionhost

import (
	"context"
	"testing"
)

// OpenAt and StartAt on one socket are one tmux server and, in StartAt, one control connection that Run connects once.
func TestOpenAtWritesShowInStartAtsSnapshotAfterOneRun(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host, shared := StartAt(tmux, sock)
	if shared == nil {
		t.Fatal("StartAt gave no *Host for the code that still takes one")
	}
	done := make(chan struct{})
	go func() { host.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	select {
	case <-host.Ready():
	case <-done:
		t.Fatal("Run returned before the host was ready")
	}
	select {
	case <-shared.Ready():
	default:
		t.Error("the *Host is not ready after the SessionHost's one Run: it has a connection of its own")
	}

	ops := OpenAt(tmux, sock)
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "ship", Dir: t.TempDir(), Options: [][2]string{{"name", "ship"}}, Argv: []string{"sleep", "300"}}); err != nil {
		t.Fatalf("StartSession through OpenAt: %v", err)
	}
	if err := ops.SetOptions(ctx, SessionTarget("ship"), []Option{{Name: "title", Value: "via OpenAt"}}); err != nil {
		t.Fatalf("SetOptions through OpenAt: %v", err)
	}
	if err := host.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	snap, _ := host.Snapshot()
	if len(snap) != 1 || snap[0].Options["title"] != "via OpenAt" {
		t.Errorf("Snapshot after Sync = %+v, want the ship with the title written through OpenAt", snap)
	}
	if got := titles(shared)["ship"]; got != "via OpenAt" {
		t.Errorf("the *Host sees title %q, want %q: it is not the SessionHost's own host", got, "via OpenAt")
	}
}
