//go:build e2e

package main

import (
	"os"

	"github.com/jbuffin/admiral/internal/station"
)

// A test build never reads the machine it runs on: unset, both names are empty. A release is built without this file.
func stationLookup() station.Lookup {
	return station.Lookup{
		ComputerName: func() (string, error) { return os.Getenv("ADMIRAL_COMPUTER_NAME_TEST"), nil },
		Hostname:     func() (string, error) { return "", nil },
	}
}
