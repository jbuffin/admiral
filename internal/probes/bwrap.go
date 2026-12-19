package probes

import (
	"os/exec"
	"runtime"
)

var (
	sandboxGOOS     = runtime.GOOS
	sandboxLookPath = exec.LookPath
)

// BubblewrapWarning is what to tell the engineer when Claude's sandbox has no bubblewrap to run on, or "" on a Mac or
// when bwrap is on PATH. Claude Code on Linux sandboxes with bwrap; without it a ship runs unsandboxed.
func BubblewrapWarning() string { return BubblewrapWarningFor(sandboxGOOS, sandboxLookPath) }

// BubblewrapWarningFor is BubblewrapWarning for a platform and a PATH lookup of the caller's choosing.
func BubblewrapWarningFor(goos string, lookPath func(string) (string, error)) string {
	if goos != "linux" {
		return ""
	}
	if _, err := lookPath("bwrap"); err == nil {
		return ""
	}
	return "bwrap (bubblewrap) is not on PATH, so Claude's sandbox cannot run and its ships run unsandboxed. Install it: sudo apt install bubblewrap, sudo dnf install bubblewrap or sudo pacman -S bubblewrap"
}

// withBubblewrapNote adds the missing-bwrap cause to a sandbox probe that did not pass and was not inconclusive, so the engineer sees why;
// a pass is left as the run showed it.
func withBubblewrapNote(o Outcome) Outcome {
	if o.Passed || o.Inconclusive {
		return o
	}
	if w := BubblewrapWarning(); w != "" {
		o.Detail += " (bwrap is not on PATH)"
	}
	return o
}
