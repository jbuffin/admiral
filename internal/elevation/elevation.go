// Package elevation refuses elevated and root runs of the admiral command.
package elevation

import "errors"

var errNotWritten = errors.New("the elevation gate is not written yet")

// Elevated reports whether a process with these facts counts as elevated.
func Elevated(goos string, euid int, tokenElevated bool) bool { return false }

// Check refuses an elevated run of every command the gate does not exempt.
func Check(args []string, elevated bool) error { return errNotWritten }

// Current reports whether this process counts as elevated.
func Current() bool { return false }
