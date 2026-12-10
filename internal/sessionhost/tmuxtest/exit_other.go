//go:build unix && !darwin && !linux

package tmuxtest

import (
	"syscall"
	"time"
)

// waitExit reports whether pid exited within d. Without kqueue or a pidfd here, it checks for the pid now and then.
func waitExit(pid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}
