//go:build !windows

package sessionhost

import "syscall"

// reapServer sends the tmux server the SIGCHLD it lost, so it waits on every child, as tmux 3.6 does itself.
func reapServer(pid int) error { return syscall.Kill(pid, syscall.SIGCHLD) }
