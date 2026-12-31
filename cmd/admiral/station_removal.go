package main

import (
	"slices"

	"github.com/jbuffin/admiral/internal/auth"
)

// stationCleanup settles what this station holds about another before it drops it.
func stationCleanup(keepPRs, leaveShips, dropOffline func(station string) error) func(string) error {
	return func(id string) error {
		// The pull requests are read from the ships as the station still has them.
		for _, clean := range []func(string) error{keepPRs, leaveShips, dropOffline} {
			if err := clean(id); err != nil {
				return err
			}
		}
		return nil
	}
}

func pairedCheck(paired func() []auth.PairedStation) func(string) bool {
	return func(id string) bool {
		return slices.ContainsFunc(paired(), func(s auth.PairedStation) bool { return s.ID == id })
	}
}
