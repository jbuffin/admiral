package procexit

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// wait reports whether pid exited within d, told by the kernel (a pidfd turns readable) rather than by polling.
func wait(pid int, d time.Duration, watched func() error) (bool, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		if errors.Is(err, unix.ESRCH) { // already gone
			return true, nil
		}
		return false, err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := watched(); err != nil {
		return false, err
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, int(d.Milliseconds()))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err == nil && n > 0, err
	}
}
