package main

import (
	"context"
	"testing"

	"github.com/jbuffin/admiral/internal/tailscale"
)

func TestTailscaleIsAskedForPeersOnlyWhileTailscaleModeIsOn(t *testing.T) {
	on, asked := false, 0
	peers := peersInTailscaleMode(func() bool { return on }, func(context.Context) ([]tailscale.Peer, error) {
		asked++
		return nil, nil
	})
	if _, err := peers(context.Background()); err == nil || asked != 0 {
		t.Fatalf("mode off: %v, asked %d times, want a refusal that runs nothing", err, asked)
	}
	on = true
	if _, err := peers(context.Background()); err != nil || asked != 1 {
		t.Fatalf("mode on: %v, asked %d times, want one listing", err, asked)
	}
}
