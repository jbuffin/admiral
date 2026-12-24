package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/home"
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
	for _, w := range gitBashWarnings() {
		fmt.Fprintln(std.Out, "warning: "+w)
		warned = true
	}
	if !warned {
		fmt.Fprintln(std.Out, "no problems found")
	}
	return nil
}

// gitBashWarnings only reads: it never makes a home, and leaves a config.json it cannot read to the commands that need it.
func gitBashWarnings() []string {
	if hostGOOS != "windows" {
		return nil
	}
	dir, err := home.Path()
	if err != nil {
		return nil
	}
	// With no config.json yet, setup still needs Git Bash for a Claude dock.
	if _, err := os.Stat(filepath.Join(dir, config.FileName)); err != nil {
		if err := missingGitBash(config.Fleet{Harnesses: []config.Harness{{Name: "claude"}}}); err != nil {
			return []string{err.Error()}
		}
		return nil
	}
	data, err := config.ReadConfig(dir)
	if err != nil {
		return nil
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range cfg.Fleets {
		if err := missingGitBash(f); err != nil {
			out = append(out, fmt.Sprintf("fleet %s: %v", f.Key, err))
		}
	}
	return out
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
