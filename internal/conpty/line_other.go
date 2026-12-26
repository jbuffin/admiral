//go:build !windows

package conpty

// LineLength is 0 where there are no pseudoconsoles to start on.
func LineLength([]string) int { return 0 }
