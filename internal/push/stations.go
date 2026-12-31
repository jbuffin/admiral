package push

import (
	"encoding/json"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/textsafe"
)

// The messages one station sends another on the socket the other holds to it.
const (
	pushType      = "push"
	pushClearType = "push_clear"
	alertType     = "alert"
)

type stationPush struct {
	Type string `json:"type"`
	Kind Kind   `json:"kind"`
	Payload
}

type stationClear struct {
	Type string `json:"type"`
	Tag  string `json:"tag"`
}

// Stations is the part of the server's hub the station sink needs.
type Stations interface{ SendStations(v any) }

// StationSink hands every decided event to the paired stations, which deliver it to their own devices and windows.
type StationSink struct{ q chan any }

// NewStationSink queues and writes from one goroutine in order, so a slow station never holds up the feed.
func NewStationSink(to Stations) *StationSink {
	s := &StationSink{q: make(chan any, 64)}
	go func() {
		for v := range s.q {
			to.SendStations(v)
		}
	}()
	return s
}

func (s *StationSink) Deliver(d Decided) {
	var msg any
	switch d.Outcome {
	case Push:
		msg = stationPush{Type: pushType, Kind: d.Event.Kind, Payload: PayloadOf(d.Event)}
	case Clear:
		msg = stationClear{Type: pushClearType, Tag: d.Event.Key}
	case Alert:
		msg = alertMessage{Type: alertType, Payload: PayloadOf(d.Event)}
	default:
		return
	}
	select {
	case s.q <- msg:
	default:
		log.Print("push: a slow station's queue is full; dropped an event for the paired stations")
	}
}

const (
	// maxReceivedID is the longest tag, fleet key or id another station may name; a longer one is dropped, never cut.
	maxReceivedID = 512
	// maxReceived keeps a payload inside what one Web Push can carry.
	maxReceived = 3 << 10
)

var targets = map[string]bool{TargetPeek: true, TargetShip: true, TargetRoutine: true, TargetChat: true, TargetTerminal: true}

// Receiver takes another station's messages to this station's own sinks. They never go back through the Watcher or
// to a station, so an event is never sent on.
type Receiver struct{ sinks []Sink }

func NewReceiver(sinks ...Sink) *Receiver { return &Receiver{sinks} }

// Received delivers one message from the paired station stationID. Everything in it is untrusted.
func (r *Receiver) Received(stationID string, msg []byte) {
	var m stationPush
	if json.Unmarshal(msg, &m) != nil {
		return
	}
	var outcome Outcome
	switch m.Type {
	case pushType:
		outcome = Push
	case pushClearType:
		outcome = Clear
	case alertType:
		outcome = Alert
	default:
		return
	}
	p := m.Payload
	if p.Tag == "" || outcome == Push && !pushing[m.Kind] || outcome != Clear && !targets[p.Target] {
		return
	}
	for _, id := range []string{p.Tag, p.Fleet, p.Session, p.Item, p.Crew, p.Routine, p.Message} {
		if len(id) > maxReceivedID || !utf8.ValidString(id) || strings.ContainsFunc(id, textsafe.Hidden) {
			return
		}
	}
	// The station is the paired one the message came from, never what it says, and its tags are kept apart from ours.
	ev := Event{Station: stationID, Key: stationID + ":" + p.Tag}
	if outcome == Push {
		ev.Kind = m.Kind
	}
	if outcome != Clear {
		ev.Fleet, ev.Session, ev.Item, ev.Crew, ev.Routine, ev.Message = p.Fleet, p.Session, p.Item, p.Crew, p.Routine, p.Message
		ev.Target, ev.Merge = p.Target, p.Merge
		ev.FleetName, ev.Name, ev.Text = oneLine(p.FleetName), oneLine(p.Name), oneLine(p.Line)
	}
	if b, err := json.Marshal(PayloadOf(ev)); err != nil || len(b) > maxReceived {
		return
	}
	for _, s := range r.sinks {
		deliver(s, Decided{ev, outcome})
	}
}
