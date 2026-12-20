package cli

import (
	"fmt"
	"os/exec"
	"runtime"

	"github.com/jbuffin/admiral/internal/probes"
)

// doctorGOOS and doctorLookPath are the host the checks read; a test sets them to see another platform and PATH.
var (
	doctorGOOS     = runtime.GOOS
	doctorLookPath = exec.LookPath
	doctorSnapRoot = probes.SnapRoot
)

// Doctor prints what is wrong with this machine for Admiral, as warnings; it never fails on one.
func Doctor(args []string, std IO) error {
	fs := newFlags("doctor")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("%s", Usage("doctor"))
	}
	warned := false
	if w := probes.BubblewrapWarningFor(doctorGOOS, doctorLookPath); w != "" {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if w := probes.CopilotSnapWarningFor(doctorGOOS, doctorLookPath, doctorSnapRoot); w != "" {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if !warned {
		fmt.Fprintln(std.Out, "no problems found")
	}
	return nil
}
