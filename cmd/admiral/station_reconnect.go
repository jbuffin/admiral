//go:build !e2e

package main

import "context"

// stationReconnectHold holds nothing, except in the e2e build.
func stationReconnectHold() func(context.Context) { return nil }
