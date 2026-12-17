//go:build e2e

package main

import (
	"cmp"
	"os"
	"runtime"
)

// ADMIRAL_RISK_TEST_PLATFORM gives a Linux runner a station with a risk list. A release is built without this file.
func riskPlatform() string { return cmp.Or(os.Getenv("ADMIRAL_RISK_TEST_PLATFORM"), runtime.GOOS) }
