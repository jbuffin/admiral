package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/push"
)

type fakePushHub struct {
	watching  bool
	connected []string
	sent      chan string // the tag of each message sent to the stations
}

func (h *fakePushHub) Watching() bool     { return h.watching }
func (h *fakePushHub) Stations() []string { return h.connected }
func (h *fakePushHub) SendStations(v any) {
	var m struct{ Tag string }
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &m)
	h.sent <- m.Tag
}

func TestPushesAcrossStationsCountAWindowWatchedOnAnyAndNeverSendOnAReceivedEvent(t *testing.T) {
	const other = "0123456789abcdef0123456789abcdef"
	hub := &fakePushHub{connected: []string{other}, sent: make(chan string, 4)}
	var asked []string
	elsewhere := false
	local := &push.Recorder{}
	watched, sinks, received := pushAcrossStations(hub, func(ids []string) bool { asked = ids; return elsewhere }, local)

	if watched() || !slices.Equal(asked, hub.connected) {
		t.Errorf("watched with no window, or asked about %v instead of the connected %v", asked, hub.connected)
	}
	elsewhere = true
	if !watched() {
		t.Error("a window watched on another station was not counted")
	}
	elsewhere, hub.watching = false, true
	if !watched() {
		t.Error("a window watched here was not counted")
	}

	received(other, []byte(`{"type":"push","kind":"ship_question","target":"peek","tag":"theirs"}`))
	for _, s := range sinks {
		s.Deliver(push.Decided{Event: push.Event{Key: "ours"}, Outcome: push.Clear})
	}
	// The station queue is in order, so anything sent on from the received push would come first.
	if got := <-hub.sent; got != "ours" {
		t.Errorf("the stations were sent %q, want only this station's own event", got)
	}
	if got := local.Events(); len(got) != 2 || got[0].Event.Station != other {
		t.Errorf("this station's sinks got %+v, want the other station's push and our clear", got)
	}
}
