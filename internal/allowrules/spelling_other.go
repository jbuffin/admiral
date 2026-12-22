//go:build !windows

package allowrules

// respelled is false off Windows, where a file opens only under its own name.
func respelled(string) bool { return false }

// otherSpellings is none off Windows.
func otherSpellings(string) []string { return nil }
