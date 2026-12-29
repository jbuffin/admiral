//go:build !windows

package sessionhost

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// lockWaits holds one blocked flock per path, as each ties up a thread until the lock is free.
var lockWaits sync.Map

// flockFree closes its channel once no process holds path's lock; no file means no lock.
func flockFree(path string) <-chan struct{} {
	free := make(chan struct{})
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a FIFO there would block a plain open for good
	if err != nil {
		close(free)
		return free
	}
	if other, waiting := lockWaits.LoadOrStore(path, free); waiting {
		_ = f.Close()
		return other.(chan struct{})
	}
	go func() {
		defer close(free)
		defer lockWaits.Delete(path)
		defer func() { _ = f.Close() }()
		// Shared and dropped at once, so a tmux client wanting the lock is not held up.
		for errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH), syscall.EINTR) {
		}
		// A child forked meanwhile may still share the descriptor, so closing is not enough.
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()
	return free
}
