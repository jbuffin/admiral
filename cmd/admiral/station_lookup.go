//go:build !e2e

package main

import "github.com/jbuffin/admiral/internal/station"

func stationLookup() station.Lookup { return station.SystemLookup() }
