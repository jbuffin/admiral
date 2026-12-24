package main

import (
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

// inboxShip is what an inbox item says of its ship: live, then lost, then kept from a ship that sailed off.
func inboxShip(svc *ships.Service, st *state.Store) func(session string) (inbox.ShipInfo, bool) {
	return func(session string) (inbox.ShipInfo, bool) {
		if sh, ok := svc.Known(session); ok {
			return inbox.ShipInfo{Name: sh.Name, Title: sh.Title, Harness: sh.Harness, Fleet: sh.Fleet, FleetName: sh.FleetName, FleetColor: sh.FleetColor}, true
		}
		k, ok := st.KeptInbox(session)
		return inbox.ShipInfo{Name: k.Name, Harness: k.Harness, Fleet: k.Fleet, FleetName: k.FleetName, FleetColor: k.FleetColor}, ok
	}
}
