package inbox_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

func fillers(t *testing.T, n, pad int) []inbox.Item {
	t.Helper()
	out := make([]inbox.Item, n)
	for i := range out {
		id := "f" + strconv.Itoa(i)
		q := question(id, "2026-10-22T10:00:00Z")
		q["pad"] = strings.Repeat("x", pad)
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		if out[i], err = inbox.ParseItem(b, "_chat-work", id); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestTheListGoesOutWholeExactlyWhenAStationIsToldItIsComplete(t *testing.T) {
	v := newStationInbox(t)
	var listed atomic.Pointer[[]inbox.Item]
	v.s.ChatQuestions = func() []inbox.Item {
		if p := listed.Load(); p != nil {
			return *p
		}
		return nil
	}
	station := v.dial("/ws/v1", http.Header{"X-Test-Station": {otherStation}})
	check := func(when string, change func(), want bool) {
		t.Helper()
		// A large message needs a reader while it is sent.
		done := make(chan struct{})
		go func() { defer close(done); change() }()
		got := string(nextInboxFields(t, station)["complete"])
		<-done
		if got != strconv.FormatBool(want) {
			t.Errorf("%s: complete = %s, want %t", when, got, want)
		}
		if got := v.s.StationListWhole(); got != want {
			t.Errorf("%s: StationListWhole = %t, want %t", when, got, want)
		}
	}
	nextInboxFields(t, station)
	if v.s.StationListWhole() {
		t.Error("before the first scan: StationListWhole = true, want false")
	}
	list := func(items []inbox.Item) func() {
		return func() { listed.Store(&items); v.s.Changed() }
	}
	check("after the first scan", v.s.Refresh, true)
	check("over the item bound", list(fillers(t, inbox.MaxStationItems+1, 0)), false)
	check("under both bounds again", list(fillers(t, 2, 0)), true)
	check("over the byte bound", list(fillers(t, 5, 900<<10)), false)
}

func TestAChangeWhileTheListIsBeingWeighedIsNotLost(t *testing.T) {
	v := newStationInbox(t)
	v.s.Refresh()
	over := fillers(t, inbox.MaxStationItems+1, 0)
	var grown atomic.Bool
	v.s.ChatQuestions = func() []inbox.Item {
		if grown.CompareAndSwap(false, true) {
			// The list grows, and says so, after this read of it.
			v.s.Changed()
			return nil
		}
		return over
	}
	v.s.StationListWhole()
	if v.s.StationListWhole() {
		t.Error("StationListWhole = true for a list that grew past the item bound")
	}
}
