package main

import (
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

// wireStationLaunches gives the relay what only this station can do for a launch on another one.
func wireStationLaunches(r *relay.Relay, s *ships.Service) {
	r.Orders, r.Chat, r.OwnFleet = s, s, s.ShipFleet
}
