package sessionhost

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestLostFixAServerWhoseProbeIsUnclearIsNotReadUntilItAnswersOrDies(t *testing.T) {
	t.Parallel()
	for name, dies := range map[string]bool{"it answers": false, "it dies": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFleetRig(t)
			r.mkTmuxDir()
			a := r.fleetSock("a")
			r.serve(a, "old")
			var settled atomic.Bool
			probe := r.set.probe
			r.set.probe = func(ctx context.Context, sock string) (probeResult, error) {
				if sock == a && !settled.Load() {
					return probeUnclear, errors.New("no answer")
				}
				return probe(ctx, sock)
			}
			r.start()

			if !r.set.ReadFor("") || r.set.ReadFor(a) || r.set.ReadAll() {
				t.Errorf("ReadFor(none) %v, ReadFor(a) %v, ReadAll %v; want true, false, false", r.set.ReadFor(""), r.set.ReadFor(a), r.set.ReadAll())
			}
			if dies {
				r.kill(a)
			}
			settled.Store(true)

			within(t, "a counts as read", func() bool { return r.set.ReadFor(a) && r.set.ReadAll() })
			if dies {
				if got := r.set.State(a); got != MemberAbsent {
					t.Errorf("State(a) = %v for a dead server, want absent", got)
				}
				return
			}
			r.wantUp(a)
			if !r.set.TakeLate("old") {
				t.Error("a session that was there before the late join is news")
			}
		})
	}
}

func TestLostFixAServerThatNeverAnswersDoesNotHoldDiscovery(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, b := r.fleetSock("a"), r.fleetSock("b")
	r.serve(a, "old")
	r.serve(b, "other")
	fake := tmuxtest.New(t, r.home)
	fake.HangCommand(a, "list-sessions")
	r.set.tmux = fake.Path
	probe := r.set.probe
	r.set.probe = func(ctx context.Context, sock string) (probeResult, error) {
		if sock == a { // only the hung socket's probe is cut short, so a loaded runner cannot fail the others
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
		}
		return probe(ctx, sock)
	}

	r.start()

	if !r.set.ReadFor(b) || r.set.ReadFor(a) || r.set.ReadAll() {
		t.Errorf("ReadFor(b) %v, ReadFor(a) %v, ReadAll %v; want true, false, false", r.set.ReadFor(b), r.set.ReadFor(a), r.set.ReadAll())
	}
	fake.Release(a)
	within(t, "a counts as read", func() bool { return r.set.ReadFor(a) && r.set.ReadAll() })
}
