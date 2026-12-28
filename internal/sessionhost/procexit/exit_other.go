//go:build unix && !darwin && !linux

package procexit

import (
	"syscall"
	"time"
)

// wait reports whether pid exited within d. Without kqueue or a pidfd here, it checks for the pid now and then.
func wait(pid int, d time.Duration, watched func() error) (bool, error) {
	if err := watched(); err != nil {
		return false, err
	}
	deadline := time.Now().Add(d)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true, nil
}
