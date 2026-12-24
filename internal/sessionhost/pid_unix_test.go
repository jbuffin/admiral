//go:build unix

package sessionhost

import (
	"errors"
	"syscall"
)

func killPID(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }

func pidGone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
