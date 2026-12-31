package relay_test

// What a station says of its watched windows and its pushes, as this Admiral takes it.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

type watchingRig struct {
	*watched
	l     *link
	clock *watchingClock
	marks int
}

type watchingClock struct{ now chan time.Time }

func (c *watchingClock) Now() time.Time {
	t := <-c.now
	c.now <- t
	return t
}

func (c *watchingClock) advance(d time.Duration) { c.now <- (<-c.now).Add(d) }

func newWatchingRig(t *testing.T) *watchingRig {
	t.Helper()
	clock := &watchingClock{now: make(chan time.Time, 1)}
	clock.now <- time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f := newFakeStation(t, nil)
	w := watch(t, f, func(r *relay.Relay) { r.Now = clock.Now })
	return &watchingRig{watched: w, l: recv(t, w.ctx, f.links, "the station's connection"), clock: clock}
}

// say sends the station's frames and waits until the relay has read them.
func (r *watchingRig) say(frames ...string) {
	r.t.Helper()
	r.marks++
	mark := fmt.Sprintf("mark%d", r.marks)
	for _, f := range append(frames, inboxFrame(mark)) {
		r.l.send <- f
	}
	r.waitItems(aID + "/" + mark)
}

func watchingFrame(forMS int64) string { return fmt.Sprintf(`{"type":"watching","for_ms":%d}`, forMS) }

func (r *watchingRig) want(want bool, when string) {
	r.t.Helper()
	if got := r.r.WatchedElsewhere([]string{aID}); got != want {
		r.t.Errorf("%s: watched elsewhere %v, want %v", when, got, want)
	}
}

func TestAStationsWatchingCountsForAsLongAsItSaidAndOnlyWhileItCanBeToldOfThePush(t *testing.T) {
	t.Parallel()
	r := newWatchingRig(t)
	r.want(false, "before the station says anything")
	r.say(watchingFrame(30000))
	r.want(true, "as soon as it says so")
	if r.r.WatchedElsewhere(nil) || r.r.WatchedElsewhere([]string{bID}) {
		t.Error("a station that is not connected to this hub counts as watched, though its window would hear no chime")
	}
	r.clock.advance(29 * time.Second)
	r.want(true, "29 s later")
	r.say(watchingFrame(30000))
	r.clock.advance(29 * time.Second)
	r.want(true, "29 s after saying it again")
	r.clock.advance(2 * time.Second)
	r.want(false, "31 s after saying it again")
}

func TestAStationsWatchingEndsOnZeroIgnoresANegativeAndNeverOutlastsTheWatchWindow(t *testing.T) {
	t.Parallel()
	r := newWatchingRig(t)
	r.say(watchingFrame(30000), watchingFrame(-5))
	r.want(true, "after a negative duration")
	r.say(watchingFrame(0))
	r.want(false, "after zero")
	// Large enough to overflow a time.Duration if converted before it is clamped.
	r.say(watchingFrame(1 << 62))
	r.want(true, "after a huge duration")
	r.clock.advance(server.WatchWindow - time.Second)
	r.want(true, "just inside the watch window")
	r.clock.advance(2 * time.Second)
	r.want(false, "past the watch window")
}

func TestAStationsWatchingEndsWithItsConnection(t *testing.T) {
	t.Parallel()
	r := newWatchingRig(t)
	r.say(watchingFrame(90000))
	r.want(true, "while connected")
	close(r.l.drop)
	// The relay asks for the delay only once it is done with the dropped connection.
	recv(t, r.ctx, r.delay.asked, "a reconnect delay")
	r.want(false, "once the connection ended")
}

func TestAStationsPushClearAndAlertAreHandedOnUnderItsPairedID(t *testing.T) {
	t.Parallel()
	type handed struct {
		station string
		msg     []byte
	}
	got := make(chan handed, 8)
	f := newFakeStation(t, nil)
	w := watch(t, f, func(r *relay.Relay) {
		r.Pushed = func(station string, msg []byte) { got <- handed{station, append([]byte(nil), msg...)} }
	})
	l := recv(t, w.ctx, f.links, "the station's connection")
	l.send <- shipsFrame(aID + "/saltpaw")
	sent := []string{
		`{"type":"push","kind":"ship_question","tag":"s1","station":"` + bID + `"}`,
		`{"type":"push_clear","tag":"s1","station":"` + bID + `"}`,
		`{"type":"alert","tag":"s1","station":"` + bID + `"}`,
	}
	for _, frame := range sent {
		l.send <- frame
	}
	for _, frame := range sent {
		h := recv(t, w.ctx, got, "a message handed on")
		var want, have map[string]any
		_ = json.Unmarshal([]byte(frame), &want)
		_ = json.Unmarshal(h.msg, &have)
		if h.station != aID || !reflect.DeepEqual(have, want) {
			t.Errorf("handed on %s from %q, want %s from the paired ID", h.msg, h.station, frame)
		}
	}
}
