package ships

import (
	"maps"
	"sync"
	"testing"
)

func TestStationGroupAnOpenSocketIsToldWhichStationsArePaired(t *testing.T) {
	t.Parallel()
	f, _, dial := mergeFixture(t)
	var mu sync.Mutex
	paired := map[string]string{otherStation: "Far"}
	f.s.PairedStations = func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(paired)
	}
	next := dial.raw("/ws/v1", "")
	if got := string(next()["paired"]); got != `["`+otherStation+`"]` {
		t.Fatalf("paired = %s", got)
	}

	mu.Lock()
	clear(paired)
	mu.Unlock()
	f.s.StationShipsChanged()
	// Messages queued before the change may still arrive; the dialer's deadline ends the wait.
	for string(next()["paired"]) != `[]` {
	}
}
