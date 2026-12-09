package attention_test

// A crossed ship that needs the engineer is one thing waiting, wherever it is listed from.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestACrossedShipThatNeedsYouCountsOnceWhenTwoListsHoldIt(t *testing.T) {
	const there = "22222222222222222222222222222222"
	const here = "11111111111111111111111111111111"
	onItsStation := ships.Ship{Session: "far-gull", Fleet: "work", Status: "needs_you", Reason: "stop", StopSince: "2026-12-01T10:00:00Z", LaunchingStation: here, LaunchingFleet: "alpha"}
	relayed := onItsStation
	relayed.Station = there
	if got := attention.Count([]ships.Ship{onItsStation, relayed}, nil); got != 1 {
		t.Errorf("Count = %d, want 1: the same crossed ship listed locally and relayed from %s waits once", got, there)
	}
	other := ships.Ship{Session: "calm-otter", Fleet: "work", Status: "needs_you", Reason: "stop", StopSince: "2026-12-01T10:00:00Z"}
	if got := attention.Count([]ships.Ship{onItsStation, relayed, other}, nil); got != 2 {
		t.Errorf("Count = %d, want 2: the crossed ship once and calm-otter once", got)
	}
}
