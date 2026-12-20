package probes

import (
	"os/exec"
	"runtime"
	"strings"
)

var (
	sandboxGOOS     = runtime.GOOS
	sandboxLookPath = exec.LookPath
)

// sandboxTools are the programs Claude's Linux sandbox runs on: the program to look up and the distro package that has it.
var sandboxTools = []struct{ bin, pkg string }{{"bwrap", "bubblewrap"}, {"socat", "socat"}}

// BubblewrapWarning is what to tell the engineer when Claude's sandbox lacks a program to run on, or "" on a Mac or when
// bwrap and socat are both on PATH. Claude Code on Linux sandboxes with bubblewrap and socat; without them a ship runs unsandboxed.
func BubblewrapWarning() string { return BubblewrapWarningFor(sandboxGOOS, sandboxLookPath) }

// BubblewrapWarningFor is BubblewrapWarning for a platform and a PATH lookup of the caller's choosing.
func BubblewrapWarningFor(goos string, lookPath func(string) (string, error)) string {
	if goos != "linux" {
		return ""
	}
	var bins, pkgs []string
	for _, t := range missingSandboxTools(lookPath) {
		bins = append(bins, t.bin)
		pkgs = append(pkgs, t.pkg)
	}
	if len(bins) == 0 {
		return ""
	}
	what := bins[0] + " is not on PATH"
	if len(bins) == 2 {
		what = "bwrap (bubblewrap) and socat are not on PATH"
	} else if bins[0] == "bwrap" {
		what = "bwrap (bubblewrap) is not on PATH"
	}
	list := strings.Join(pkgs, " ")
	return what + ", so Claude's sandbox cannot run and its ships run unsandboxed. Install " + list +
		": sudo apt install " + list + ", sudo dnf install " + list + " or sudo pacman -S " + list
}

func missingSandboxTools(lookPath func(string) (string, error)) []struct{ bin, pkg string } {
	var missing []struct{ bin, pkg string }
	for _, t := range sandboxTools {
		if _, err := lookPath(t.bin); err != nil {
			missing = append(missing, t)
		}
	}
	return missing
}

// withBubblewrapNote adds the missing-program cause to a sandbox probe that did not pass and was not inconclusive, so the engineer sees why;
// a pass is left as the run showed it. A sandbox that cannot start replaces the two details it makes vague and leaves every other detail alone.
func withBubblewrapNote(o Outcome, t Target) Outcome {
	if o.Passed || o.Inconclusive || sandboxGOOS != "linux" {
		return o
	}
	var notes []string
	for _, tool := range missingSandboxTools(sandboxLookPath) {
		notes = append(notes, tool.bin+" is not on PATH")
	}
	if len(notes) > 0 {
		o.Detail += " (" + strings.Join(notes, ", ") + ")"
		return o
	}
	if o.Detail != detailWriteInsideCloneFailed && o.Detail != detailNoRegistryNetwork {
		return o
	}
	if f := t.sandboxFault(); f.Any() {
		o.Detail = f.short()
	}
	return o
}
