package main

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// lateHost holds Run back until released, and says when its start is being awaited.
type lateHost struct {
	sessionhost.SessionHost
	awaited, release chan struct{}
}

func (h lateHost) Run(ctx context.Context) {
	select {
	case <-h.release:
		h.SessionHost.Run(ctx)
	case <-ctx.Done():
	}
}

func (h lateHost) Started() <-chan struct{} {
	close(h.awaited)
	return h.SessionHost.(interface{ Started() <-chan struct{} }).Started()
}

func TestAdmiralServesOnceTheShipHostTakesALaunch(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := tmuxtest.Dir(t, "st")
	real, _ := sessionhost.StartAt(tmux, filepath.Join(home, "tmux.sock"), func() []string { return []string{"work"} })
	late := lateHost{SessionHost: real, awaited: make(chan struct{}), release: make(chan struct{})}
	started := make(chan struct{})
	ctx := tmuxtest.Go(t, func(ctx context.Context) {
		var background sync.WaitGroup
		shipHost{sessions: late, run: late.Run}.start(ctx, &background)
		close(started)
		background.Wait()
	})

	select {
	case <-late.awaited:
	case <-started:
		t.Fatal("start returned without waiting for the host's Run")
	}
	close(late.release)
	<-started
	if err := late.EnsureFleet(ctx, "work"); err != nil {
		t.Fatalf("a launch right after start: %v", err)
	}
	// Teardown's kill-server misses a station server that is still starting.
	<-late.Ready()
}
