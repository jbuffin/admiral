//go:build !darwin && !linux

package stationload

// Host is this machine's source: only macOS and Linux are read.
func Host() Source { return Unsupported() }
