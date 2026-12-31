package main

import (
	"testing"

	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestALaunchOnAnotherStationUsesThisStationsOrdersAndChat(t *testing.T) {
	t.Parallel()
	r, s := &relay.Relay{}, &ships.Service{}
	wireStationLaunches(r, s)
	if r.Orders != relay.Orders(s) || r.Chat != relay.Chat(s) {
		t.Errorf("the relay got orders %v and chat %v, want the ships service for both", r.Orders, r.Chat)
	}
}
