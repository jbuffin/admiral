//go:build !e2e

package main

import "runtime"

func riskPlatform() string { return runtime.GOOS }
