package push_test

// What a station tells the paired stations of its pushes, and what it does with theirs.

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/push"
	"github.com/jbuffin/admiral/internal/ships"
)

const otherStationID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// stationLog stands for the hub's station sockets; with a gate set, a send blocks until the gate closes.
type stationLog struct {
	gate chan struct{}
	sent chan []byte
}

func (l *stationLog) SendStations(v any) {
	if l.gate != nil {
		<-l.gate
	}
	b, _ := json.Marshal(v)
	l.sent <- b
}

func testDeadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func (l *stationLog) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case b := <-l.sent:
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("not JSON: %s", b)
		}
		return m
	case <-testDeadline(t).Done():
		t.Fatal("no message reached the stations")
		return nil
	}
}

func fullEvent() push.Event {
	return push.Event{Kind: push.ShipQuestion, Fleet: "f", FleetName: "Fleet", Key: "s1/q-1", Name: "Dory", Text: "has a question",
		Target: push.TargetPeek, Session: "s1", Item: "q-1", Crew: "scout", Merge: true, Routine: "r1", Message: "m-1",
		Card: "need-1", Choices: []needcard.Choice{{}}}
}

func TestTheStationsAreToldEachDecidedPushClearAndAlertAndNothingElse(t *testing.T) {
	l := &stationLog{sent: make(chan []byte, 8)}
	sink := push.NewStationSink(l)
	sink.Deliver(push.Decided{Event: fullEvent(), Outcome: push.Nothing})
	sink.Deliver(push.Decided{Event: fullEvent(), Outcome: push.Push})
	sink.Deliver(push.Decided{Event: fullEvent(), Outcome: push.Clear})
	sink.Deliver(push.Decided{Event: fullEvent(), Outcome: push.Alert})

	// Exactly these fields, so no subscription, key, card or choice can ride along.
	payload := map[string]any{"fleet": "f", "fleet_name": "Fleet", "name": "Dory", "line": "has a question", "tag": "s1/q-1",
		"target": "peek", "session": "s1", "item": "q-1", "crew": "scout", "merge": true, "routine": "r1", "message": "m-1"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range payload {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	for _, want := range []map[string]any{
		with(map[string]any{"type": "push", "kind": "ship_question"}),
		{"type": "push_clear", "tag": "s1/q-1"},
		with(map[string]any{"type": "alert"}),
	} {
		if got := l.next(t); !reflect.DeepEqual(got, want) {
			t.Errorf("the stations were sent %v, want %v", got, want)
		}
	}
}

func TestASlowStationNeverHoldsUpTheWatcher(t *testing.T) {
	l := &stationLog{gate: make(chan struct{}), sent: make(chan []byte, 8)}
	sink := push.NewStationSink(l)
	delivered := make(chan struct{})
	go func() {
		for range 3 {
			sink.Deliver(push.Decided{Event: fullEvent(), Outcome: push.Push})
		}
		close(delivered)
	}()
	select {
	case <-delivered:
	case <-testDeadline(t).Done():
		t.Fatal("Deliver waited for a station that was not reading")
	}
	close(l.gate)
	if got := l.next(t)["type"]; got != "push" {
		t.Errorf("after the station caught up it was sent %v, want the push", got)
	}
}

func frame(typ string, fields map[string]any) []byte {
	m := map[string]any{"type": typ}
	if typ == "push" {
		m["kind"] = "ship_question"
	}
	if typ != "push_clear" {
		m["name"], m["line"], m["tag"], m["target"], m["session"] = "Dory", "has a question", "s1", "peek", "s1"
	} else {
		m["tag"] = "s1"
	}
	for k, v := range fields {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

func TestAnotherStationsPushClearAndAlertReachThisStationsSinksUnderItsPairedID(t *testing.T) {
	got := &push.Recorder{}
	r := push.NewReceiver(got)
	// The message's own station and card are not believed.
	claims := map[string]any{"station": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "card": "need-1", "choices": []any{map[string]any{}}}
	r.Received(otherStationID, frame("push", claims))
	r.Received(otherStationID, frame("push_clear", claims))
	r.Received(otherStationID, frame("alert", claims))

	events := got.Events()
	if len(events) != 3 {
		t.Fatalf("the sinks got %d events, want a push, a clear and an alert: %+v", len(events), events)
	}
	want := push.Payload{Station: otherStationID, Name: "Dory", Line: "has a question", Tag: otherStationID + ":s1", Target: "peek", Session: "s1"}
	for i, outcome := range []push.Outcome{push.Push, push.Clear, push.Alert} {
		d := events[i]
		if d.Outcome != outcome {
			t.Errorf("event %d: outcome %s, want %s", i, d.Outcome, outcome)
		}
		if d.Event.Station != otherStationID || d.Event.Key != otherStationID+":s1" {
			t.Errorf("event %d: station %q key %q, want the paired ID and a key under it", i, d.Event.Station, d.Event.Key)
		}
		if d.Event.Card != "" || len(d.Event.Choices) != 0 {
			t.Errorf("event %d: card %q choices %v, want neither", i, d.Event.Card, d.Event.Choices)
		}
		if outcome != push.Clear && push.PayloadOf(d.Event) != want {
			t.Errorf("event %d: payload %+v, want %+v", i, push.PayloadOf(d.Event), want)
		}
	}
	if k := events[0].Event.Kind; k != push.ShipQuestion {
		t.Errorf("kind %q, want ship_question", k)
	}
}

func TestAnotherStationsBadMessageReachesNoSink(t *testing.T) {
	// Each id is within its own cap, so only the total drops the message that holds them all.
	long := strings.Repeat("x", 500)
	for name, bad := range map[string][]byte{
		"not JSON":            []byte("{"),
		"an unknown type":     frame("push_all", nil),
		"a push with no kind": frame("push", map[string]any{"kind": ""}),
		"an unknown kind":     frame("push", map[string]any{"kind": "made_up"}),
		"an unknown target":   frame("push", map[string]any{"target": "shell"}),
		"an alert's target":   frame("alert", map[string]any{"target": "shell"}),
		"over 3 KB in all": frame("push", map[string]any{"fleet": long, "session": long, "item": long, "crew": long,
			"routine": long, "message": long, "tag": long}),
		"a bidi rune in an id": frame("push", map[string]any{"session": "s\u202e1"}),
		"a control in a tag":   frame("push_clear", map[string]any{"tag": "s\x1b1"}),
		"an alert's id":        frame("alert", map[string]any{"fleet": "f\n"}),
	} {
		t.Run(name, func(t *testing.T) {
			got := &push.Recorder{}
			r := push.NewReceiver(got)
			r.Received(otherStationID, bad)
			for _, d := range got.Events() {
				b, _ := json.Marshal(push.PayloadOf(d.Event))
				t.Errorf("reached the sinks as %.300s", b)
			}
			before := len(got.Events())
			r.Received(otherStationID, frame("push", nil))
			if n := len(got.Events()) - before; n != 1 {
				t.Errorf("a good push after it reached the sinks %d times, want once", n)
			}
		})
	}
}

func TestAnotherStationsTextIsCleanedAndCappedOnArrival(t *testing.T) {
	got := &push.Recorder{}
	r := push.NewReceiver(got)
	r.Received(otherStationID, frame("push", map[string]any{"name": "Do\u202ery", "fleet_name": "Fle\u202eet",
		"line": "ap\u202eprove " + strings.Repeat("x", 500) + "\nsecond line"}))
	huge := strings.Repeat("y", 10<<10)
	for _, field := range []string{"fleet", "fleet_name", "name", "line", "tag", "session", "item", "crew", "routine", "message"} {
		r.Received(otherStationID, frame("push", map[string]any{field: huge}))
	}
	r.Received(otherStationID, frame("push_clear", map[string]any{"tag": huge}))

	events := got.Events()
	if len(events) == 0 {
		t.Fatal("nothing reached the sinks")
	}
	first := events[0].Event
	if first.Name != "Dory" || first.FleetName != "Fleet" {
		t.Errorf("name %q fleet %q, want the hidden runes gone", first.Name, first.FleetName)
	}
	if n := utf8.RuneCountInString(first.Text); n > 120 || !strings.HasPrefix(first.Text, "approve xxx") || strings.Contains(first.Text, "second") {
		t.Errorf("line of %d runes %.140q, want one clean line of at most 120", n, first.Text)
	}
	for _, d := range events {
		if b, _ := json.Marshal(push.PayloadOf(d.Event)); len(b) > 3<<10 || len(d.Event.Key) > 3<<10 {
			t.Errorf("%d bytes of payload and a %d byte key reached the sinks: %.200s", len(b), len(d.Event.Key), b)
		}
	}
}

func TestAReceivedPushReachesFollowersNamingItsStationAndCarriesNoCounts(t *testing.T) {
	rig := newFollowRig(t)
	conn := rig.follower()
	r := push.NewReceiver(rig.f)
	// The count here moved and has not been sent yet; a received push must not stand in for sending it.
	rig.f.Snapshot([]ships.Ship{ship("Dory", ships.StatusNeedsYou, "question")}, []inbox.Item{})

	r.Received(otherStationID, frame("push", nil))
	r.Received(otherStationID, frame("push_clear", nil))
	for _, typ := range []string{"push", "push_clear"} {
		m := rig.wantNext(conn, typ)
		if m["tag"] != otherStationID+":s1" {
			t.Errorf("%s: tag %v, want it under the other station", typ, m["tag"])
		}
		if m["station"] != otherStationID {
			t.Errorf("%s: station %v, want %s", typ, m["station"], otherStationID)
		}
		for _, k := range []string{"attention", "badge"} {
			if v, ok := m[k]; ok {
				t.Errorf("%s: carries %s %v, want no count", typ, k, v)
			}
		}
	}
	rig.f.Settle()
	if m := rig.wantNext(conn, "attention"); m.num("count") != 1 {
		t.Errorf("attention %v, want the count of 1 that was never sent", m)
	}
}
