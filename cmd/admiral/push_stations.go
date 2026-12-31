package main

import (
	"slices"

	"github.com/jbuffin/admiral/internal/push"
)

type pushHub interface {
	push.Stations
	Watching() bool
	Stations() []string
}

// pushAcrossStations joins this station's push watcher to the paired stations: what counts as watched, the sinks the
// watcher's events reach, and where another station's events go, which is this station's own sinks and never a station.
func pushAcrossStations(hub pushHub, watchedElsewhere func(connected []string) bool, local ...push.Sink) (watched func() bool, sinks []push.Sink, received func(stationID string, msg []byte)) {
	watched = func() bool { return hub.Watching() || watchedElsewhere(hub.Stations()) }
	sinks = append(slices.Clone(local), push.NewStationSink(hub))
	return watched, sinks, push.NewReceiver(local...).Received
}
