//go:build !windows

package main

import (
	"os"
	"syscall"
)

// exec replaces this process with the new Admiral at the stable path, keeping the PID so launchd sees no exit.
// Ships are tmux sessions that outlive Admiral, so the new one rebuilds them at startup. It returns only when the exec fails.
func (r *restartRequest) exec(args []string) error {
	argv := append([]string{r.path}, restartArgs(args, r.bound)...)
	return syscall.Exec(r.path, argv, restartEnv(os.Environ()))
}
