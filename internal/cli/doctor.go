package cli

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/jbuffin/admiral/internal/probes"
)

// hostGOOS, doctorLookPath, hostRun and hostReadFile are the host the checks read; a test sets them to see another platform and PATH.
var (
	hostGOOS       = runtime.GOOS
	doctorLookPath = exec.LookPath
	hostSnapRoot   = probes.SnapRoot
	hostRun        = probes.RunHostCommand
	hostReadFile   = os.ReadFile
	hostIsFile     = func(path string) bool { st, err := os.Stat(path); return err == nil && !st.IsDir() }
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
	if w := probes.BubblewrapWarningFor(hostGOOS, doctorLookPath); w != "" {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if w := probes.ClaudeSandboxWarningFor(hostGOOS, doctorLookPath, hostRun, hostReadFile); w != "" {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if w := probes.CopilotSnapWarningFor(hostGOOS, doctorLookPath, hostSnapRoot); w != "" {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if !warned {
		fmt.Fprintln(std.Out, "no problems found")
	}
	return nil
}
