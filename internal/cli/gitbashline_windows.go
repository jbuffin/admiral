package cli

import (
	"os/exec"
	"strings"
	"syscall"
)

// keepArgsForGitBash makes bash receive exactly cmd.Args, which Go's own quoting does not.
func keepArgsForGitBash(cmd *exec.Cmd) {
	line := []string{syscall.EscapeArg(cmd.Path)}
	for _, arg := range cmd.Args[1:] {
		line = append(line, msysArg(arg))
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = strings.Join(line, " ")
}
