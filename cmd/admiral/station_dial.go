package main

import (
	"context"
	"errors"

	"github.com/jbuffin/admiral/internal/tailscale"
)

// peersInTailscaleMode lists peers only while the mode is on: Admiral never runs tailscale otherwise.
func peersInTailscaleMode(on func() bool, list func(context.Context) ([]tailscale.Peer, error)) func(context.Context) ([]tailscale.Peer, error) {
	return func(ctx context.Context) ([]tailscale.Peer, error) {
		if !on() {
			return nil, errors.New("Tailscale mode is off")
		}
		return list(ctx)
	}
}
