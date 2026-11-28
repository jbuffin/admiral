package inbox_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

// heldHost is an AwaitHost that parks until release closes or the request ends, as the ships host does before its first read.
type heldHost struct {
	parked  chan struct{}
	release chan struct{}
}

func newHeldHost() *heldHost {
	return &heldHost{parked: make(chan struct{}), release: make(chan struct{})}
}

func (h *heldHost) await(ctx context.Context) (int, string) {
	close(h.parked)
	select {
	case <-h.release:
		return 0, ""
	case <-ctx.Done():
		return http.StatusServiceUnavailable, ctx.Err().Error()
	}
}

func TestALaunchBeforeTheHostsFirstReadWaitsWithoutHoldingTheAnswerLockAndThenLaunches(t *testing.T) {
	s, home, _ := newInbox(t)
	proposalIn(t, home, "wake-ok")
	proposalIn(t, home, "wake-other")
	rig := &launchRig{}
	s.LaunchProposal = rig.hook
	host := newHeldHost()
	s.AwaitHost = host.await

	done := make(chan error, 1)
	go func() {
		_, err := s.LaunchProposalItem(context.Background(), "wake-ok", nil)
		done <- err
	}()
	<-host.parked
	if err := s.DismissProposal("wake-other"); err != nil {
		t.Fatalf("another item's answer while a launch waits for the host = %v, want it unblocked", err)
	}
	if rig.count() != 0 {
		t.Fatal("the hook ran before the host's first read")
	}
	close(host.release)
	if err := <-done; err != nil {
		t.Fatalf("launch = %v, want it to go ahead once the host has read", err)
	}
	if rig.count() != 1 {
		t.Fatalf("the hook ran %d times, want once", rig.count())
	}
}

func TestALaunchWhoseRequestEndsBeforeTheHostsFirstReadIs503AndLeavesTheItem(t *testing.T) {
	s, home, _ := newInbox(t)
	proposalIn(t, home, "wake-ok")
	rig := &launchRig{}
	s.LaunchProposal = rig.hook
	host := newHeldHost()
	s.AwaitHost = host.await

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.LaunchProposalItem(ctx, "wake-ok", nil)
		done <- err
	}()
	<-host.parked
	cancel()
	status, body, ok := inbox.Refusal("wake-ok", <-done)
	if !ok || status != http.StatusServiceUnavailable || body["error"] != "context canceled" {
		t.Fatalf("refusal = %d %v (%v), want 503 naming the ended request", status, body, ok)
	}
	if rig.count() != 0 {
		t.Fatal("the hook ran for a launch whose request ended")
	}
	if len(listed(t, s)) != 1 {
		t.Fatal("the item went")
	}
}
