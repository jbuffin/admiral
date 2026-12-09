package attention_test

// A crossed ship that needs the engineer is one thing waiting, however many stations list it.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/ships"
)

func TestACrossedShipThatNeedsYouCountsOnceWhenTheStationItRunsOnAlsoReportsIt(t *testing.T) {
	far := ships.Ship{Session: "far-gull", Fleet: "work", Status: "needs_you", Reason: "stop", StopSince: "2026-12-01T10:00:00Z", LaunchingStation: aID, LaunchingFleet: "alpha"}
	g := newGroupRig(t, t.TempDir(), []ships.Ship{far}, nil, bID)
	conn := g.window()
	wantCounts(t, conn, 1, 1, "with the ship listed once")
	g.connected(station(bID, "stop:far-gull@2026-12-01T10:00:00Z"))
	wantCounts(t, conn, 1, 1, "once station B, where the ship runs, reports the same stop")
}
