// Package elevation refuses elevated and root runs of the admiral command.
package elevation

import (
	"errors"
	"os"
	"runtime"

	"github.com/jbuffin/admiral/internal/cli"
)

var errElevated = errors.New("Admiral runs as you, not as administrator: open a normal terminal, or use `admiral service start`")

// Elevated reports whether a process with these facts counts as elevated. Root on Linux doesn't:
// containers run Admiral as root.
func Elevated(goos string, euid int, tokenElevated bool) bool {
	return goos == "windows" && tokenElevated || goos == "darwin" && euid == 0
}

// Current reports whether this process counts as elevated.
func Current() bool { return Elevated(runtime.GOOS, os.Geteuid(), tokenElevated()) }

// Check refuses an elevated run of every command the gate does not exempt.
func Check(args []string, elevated bool) error {
	if !elevated || exempt(args) {
		return nil
	}
	return errElevated
}

func exempt(args []string) bool {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "help" || cli.IsHelp(args[0])) {
		return true
	}
	if len(args) == 2 && args[0] == "service" && (args[1] == "start" || args[1] == "stop" || args[1] == "restart") {
		return true
	}
	return cli.WantsHelp(args)
}
