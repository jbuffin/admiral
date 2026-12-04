//go:build !darwin

package stationload

// Host is this machine's source: only macOS is read.
func Host() Source { return Unsupported() }
