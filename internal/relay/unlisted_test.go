package relay_test

// When a station last had no list, so a caller can stop waiting for one.

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

func TestUnlistedDatesTheLastDisconnectAndIgnoresFailedRetries(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(n int) []string {
		if n == 1 {
			return []string{shipsFrame(aID + "/saltpaw")}
		}
		return nil
	})
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: f.url, Token: "fake-token-call-a"})
	var clock atomic.Int64
	clock.Store(epoch.Unix())
	at := func(d time.Duration) time.Time { return epoch.Add(d) }
	redial := make(chan time.Time)
	waiting := make(chan struct{}, 8)
	run := start(t, stations, func(r *relay.Relay) {
		r.OfflineAfter = 45 * time.Second
		r.Now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
		r.After = func(time.Duration) <-chan time.Time {
			waiting <- struct{}{}
			return redial
		}
	})
	if got := run.r.OfflineWindow(); got != 45*time.Second {
		t.Errorf("OfflineWindow = %v, want the relay's own 45s", got)
	}
	first := recv(t, run.ctx, f.links, "a connection")
	run.waitHeld(aID + "/saltpaw")
	if since, ok := run.r.Unlisted(aID); ok {
		t.Errorf("Unlisted = %v, true for a listed station, want false", since)
	}
	clock.Store(at(10 * time.Second).Unix())
	close(first.drop)
	recv(t, run.ctx, waiting, "the wait to redial")
	if since, ok := run.r.Unlisted(aID); !ok || !since.Equal(at(10*time.Second)) {
		t.Errorf("Unlisted after the drop = %v, %v, want the drop at +10s", since, ok)
	}
	clock.Store(at(40 * time.Second).Unix())
	redial <- time.Time{}
	second := recv(t, run.ctx, f.links, "a second connection")
	close(second.drop) // lists nothing, then fails again
	recv(t, run.ctx, waiting, "the wait to redial again")
	if since, ok := run.r.Unlisted(aID); !ok || !since.Equal(at(10*time.Second)) {
		t.Errorf("Unlisted after a retry that listed nothing = %v, %v, want still +10s", since, ok)
	}
	if _, ok := run.r.Unlisted("no-such-station"); ok {
		t.Error("Unlisted answered for a station that is not paired")
	}
}
