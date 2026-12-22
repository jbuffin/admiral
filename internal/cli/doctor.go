package cli

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/jbuffin/admiral/internal/config"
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
	dir, err := admiralHome()
	if err != nil {
		return err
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
	// A config.json that cannot be read is reported by the commands that need it.
	if data, err := config.ReadConfig(dir); err == nil {
		if cfg, err := config.Parse(data); err == nil {
			for _, f := range cfg.Fleets {
				if err := missingGitBash(f); err != nil {
					fmt.Fprintf(std.Out, "warning: fleet %s: %v\n", f.Key, err)
					warned = true
				}
			}
		}
	}
	if !warned {
		fmt.Fprintln(std.Out, "no problems found")
	}
	return nil
}

// missingGitBash is why f's Claude boats cannot launch on a Windows host, nil when they can.
func missingGitBash(f config.Fleet) error {
	dock, ok := f.Harness("claude")
	if !ok {
		return nil
	}
	_, err := dock.GitBash(hostGOOS, hostIsFile)
	return err
}
