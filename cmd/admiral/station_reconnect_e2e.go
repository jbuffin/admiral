//go:build e2e

package main

import (
	"context"
	"fmt"
	"os"
)

// ADMIRAL_E2E_STATION_GATE names a FIFO the test makes: a lost station isn't reconnected until the test opens it
// to write, so the test can act while the station is down. A release is built without this file.
func stationReconnectHold() func(context.Context) {
	gate := os.Getenv("ADMIRAL_E2E_STATION_GATE")
	if gate == "" {
		return nil
	}
	return func(ctx context.Context) {
		fmt.Fprintln(os.Stderr, "admiral: e2e: holding the station's reconnect")
		opened := make(chan struct{})
		go func() {
			defer close(opened)
			if f, err := os.Open(gate); err == nil {
				f.Close()
			}
		}()
		// A test that fails before opening the gate must not wedge Admiral's shutdown.
		select {
		case <-opened:
		case <-ctx.Done():
		}
	}
}
