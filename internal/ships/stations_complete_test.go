package ships

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// readHost is a host that says it has read every server only once the test sets read.
type readHost struct {
	sessionhost.SessionHost
	read  atomic.Bool
	ready chan struct{}
}

func (h *readHost) ReadAll() bool          { return h.read.Load() }
func (h *readHost) Ready() <-chan struct{} { return h.ready }

func partRead(f *mooredFixture) *readHost {
	h := &readHost{SessionHost: f.s.Host, ready: make(chan struct{})}
	close(h.ready)
	f.s.Host = h
	return h
}

func TestAStationIsToldItsShipsAreCompleteOnlyOnceEveryServerIsRead(t *testing.T) {
	t.Parallel()
	f, _, dial := mergeFixture(t)
	host := partRead(f)
	next := dial.raw("/ws/v1", otherStation)
	if got := string(next()["complete"]); got != "false" {
		t.Errorf("before every server is read: complete = %s, want false", got)
	}
	host.read.Store(true)
	f.s.StationShipsChanged()
	// Messages queued before the change may still arrive; the dialer's deadline ends the wait.
	for string(next()["complete"]) != "true" {
	}
}

func TestAStationHearsItsShipsAreCompleteThoughNoShipChanged(t *testing.T) {
	t.Parallel()
	f, _, dial := mergeFixture(t)
	host := partRead(f)
	ticks := make(chan time.Time)
	f.s.ticks = ticks
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	next := dial.raw("/ws/v1", otherStation)
	ticks <- time.Time{} // taken once the first pass is done
	host.read.Store(true)
	ticks <- time.Time{}
	for string(next()["complete"]) != "true" {
	}
}

func TestAWindowIsToldWhichStationsShipsAreHeldWhole(t *testing.T) {
	t.Parallel()
	f, _, dial := mergeFixture(t)
	f.s.StationComplete = func() []string { return nil }
	if got := string(dial.raw("/ws/v1", "")()["complete_stations"]); got != "[]" {
		t.Errorf("complete_stations = %s, want []", got)
	}
	f.s.StationComplete = func() []string { return []string{otherStation} }
	if got := string(dial.raw("/ws/v1", "")()["complete_stations"]); got != `["`+otherStation+`"]` {
		t.Errorf("complete_stations = %s", got)
	}
}
