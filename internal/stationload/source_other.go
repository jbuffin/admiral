//go:build !darwin && !linux && !windows

package stationload

// Host is this machine's source: only macOS, Linux and Windows are read.
func Host() Source { return Unsupported() }
