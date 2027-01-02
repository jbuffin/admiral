package ships

import (
	"encoding/json"
	"maps"
	"strconv"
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

func TestOnlyABrowserIsToldTheStationsRevisionAndItMovesOnlyWhenBumped(t *testing.T) {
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
	first := next()
	rev := string(first["stations_rev"])
	if _, err := strconv.ParseUint(rev, 10, 64); err != nil {
		t.Fatalf("stations_rev = %q, want a number", rev)
	}
	for who, m := range map[string]map[string]json.RawMessage{
		"a station":          dial.raw("/ws/v1", otherStation)(),
		"the classic socket": dial.raw("/ws", "")(),
	} {
		if got, ok := m["stations_rev"]; ok {
			t.Errorf("%s is told stations_rev %s", who, got)
		}
	}

	// Something else changes, so there is a second message to read the revision on.
	mu.Lock()
	clear(paired)
	mu.Unlock()
	f.s.StationShipsChanged()
	m := next()
	for string(m["paired"]) != `[]` {
		m = next()
	}
	if got := string(m["stations_rev"]); got != rev {
		t.Errorf("stations_rev went from %s to %s with no station changed", rev, got)
	}

	// A rename changes no ship, and a socket is not sent the same message twice.
	f.s.BumpStationsRev()
	f.s.StationShipsChanged()
	for string(next()["stations_rev"]) == rev {
	}
}
