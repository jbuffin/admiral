//go:build unix

// Package procexit ends a process and waits for the kernel to report its exit.
package procexit

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

// Wait reports whether pid exited within d.
func Wait(pid int, d time.Duration) bool {
	exited, _ := wait(pid, d, func() error { return nil })
	return exited
}

// End kills pid and waits up to d for it to exit. The watch is set before the kill, so the exit can't be missed.
func End(pid int, d time.Duration) error {
	if pid <= 1 { // 0 and negatives signal whole groups
		return fmt.Errorf("refusing to kill pid %d", pid)
	}
	exited, err := wait(pid, d, func() error {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	})
	if err == nil && !exited {
		err = fmt.Errorf("pid %d did not exit within %s", pid, d)
	}
	return err
}
