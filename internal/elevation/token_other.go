//go:build !windows

package elevation

func tokenElevated() bool { return false }
