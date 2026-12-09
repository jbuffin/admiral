package attention_test

// A crossed ship that needs the engineer is counted only by the station it runs on.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/ships"
)

func crossedStop() ships.Ship {
	return ships.Ship{Session: "far-gull", Fleet: "work", Status: "needs_you", Reason: "stop", StopSince: "2026-12-01T10:00:00Z"}
}

func TestTheStationACrossedShipRunsOnCountsItOnce(t *testing.T) {
	if got := attention.Count([]ships.Ship{crossedStop()}, nil); got != 1 {
		t.Errorf("Count = %d, want 1", got)
	}
}

func TestTheLaunchingStationCountsACrossedShipOnlyThroughTheStationItRunsOn(t *testing.T) {
	g := newGroupRig(t, t.TempDir(), nil, nil, bID)
	conn := g.window()
	wantCounts(t, conn, 0, 0, "on connect")
	g.connected(station(bID, "stop:far-gull@2026-12-01T10:00:00Z"))
	wantCounts(t, conn, 1, 1, "once station B, where the ship runs, reports it")
}
