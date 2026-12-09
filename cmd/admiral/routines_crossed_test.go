package main

// A crossed ship is the launching fleet's: the routines of the fleet it runs in on this station never see it as theirs.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/ships"
)

func TestARoutineOfTheRunningFleetDoesNotSeeACrossedShipAsItsOwn(t *testing.T) {
	t.Parallel()
	list := func() []ships.Ship {
		return []ships.Ship{
			{Session: "far-gull", Fleet: "work", Routine: "routine:r1", Status: "underway", LaunchingStation: "22222222222222222222222222222222", LaunchingFleet: "alpha"},
			{Session: "calm-otter", Fleet: "work", Routine: "routine:r1", Status: "underway"},
		}
	}
	var work []string
	for _, sh := range listedShips(list, "")() {
		if sh.Fleet == "work" {
			work = append(work, sh.Session)
		}
	}
	if len(work) != 1 || work[0] != "calm-otter" {
		t.Errorf("work's listed ships = %v, want only calm-otter: far-gull belongs to alpha, so work's dedupe, cap and undo must not match it", work)
	}
}

func TestARoutineOfTheLaunchingFleetSeesItsCrossedShipOnAnotherStationAsItsOwn(t *testing.T) {
	t.Parallel()
	const here = "11111111111111111111111111111111"
	relayed := ships.Ship{Session: "far-gull", Fleet: "work", Station: "22222222222222222222222222222222", Routine: "routine:r1", Status: "underway", LaunchingStation: here, LaunchingFleet: "alpha"}
	var alpha []string
	for _, sh := range listedShips(func() []ships.Ship { return []ships.Ship{relayed} }, here)() {
		if sh.Fleet == "alpha" {
			alpha = append(alpha, sh.Session)
		}
	}
	if len(alpha) != 1 {
		t.Errorf("alpha's listed ships = %v, want far-gull: alpha launched it, so alpha's dedupe, cap and undo match it", alpha)
	}
}
