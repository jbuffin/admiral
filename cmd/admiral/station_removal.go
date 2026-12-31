package main

import (
	"errors"
	"slices"

	"github.com/jbuffin/admiral/internal/auth"
)

// stationCleanup is what settles this station's own state around the drop of another.
func stationCleanup(keepPRs, leaveShips, dropOffline func(station string) error) (before, after func(string) error) {
	// The pull requests are read from the ships as the station still has them.
	return keepPRs, func(id string) error {
		return errors.Join(leaveShips(id), dropOffline(id))
	}
}

func pairedCheck(paired func() []auth.PairedStation) func(string) bool {
	return func(id string) bool {
		return slices.ContainsFunc(paired(), func(s auth.PairedStation) bool { return s.ID == id })
	}
}
