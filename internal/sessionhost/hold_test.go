package sessionhost

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestALostHostReconnectsOnlyOnceItsHoldReturns(t *testing.T) {
	t.Parallel()
	for _, stopped := range []bool{false, true} {
		name := "released"
		if stopped {
			name = "stopped while held"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			_, sock := tmuxRig(t, tmux)
			h := New(tmux, sock)
			h.pollEvery, h.retryEvery = testPoll, testPoll
			entered, release := make(chan struct{}), make(chan struct{})
			h.HoldReconnect = func(ctx context.Context) {
				select {
				case entered <- struct{}{}:
				case <-ctx.Done():
					return
				}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			events, cancel := h.Subscribe()
			defer cancel()
			ctx, stop := context.WithCancel(context.Background())
			ran := make(chan struct{})
			t.Cleanup(func() { stop(); <-ran }) // a Run still going could start the server again after tmuxRig kills it
			go func() { defer close(ran); h.Run(ctx) }()
			wait := func(what string, ch <-chan struct{}) {
				t.Helper()
				select {
				case <-ch:
				case <-time.After(10 * time.Second):
					t.Fatal("within 10s: " + what)
				}
			}
			wait("the first read", h.Ready())

			if out, err := exec.Command(tmux, "-S", sock, "kill-server").CombinedOutput(); err != nil {
				t.Fatalf("kill-server: %v\n%s", err, out)
			}
			wait("the hold after the lost connection", entered)
			// Run is parked in the hold, so nothing can reconnect until it returns.
			if exec.Command(tmux, "-S", sock, "has-session").Run() == nil {
				t.Error("a server is back while the reconnect is held")
			}
			if _, lost := h.Snapshot(); !lost {
				t.Error("the host is not lost while its reconnect is held")
			}
			if stopped {
				stop()
				wait("Run to return when stopped while held", ran)
				return
			}
			close(release)
			collect(t, events, "Resumed once the hold returned", is(Resumed, sock))
		})
	}
}
