package procexit

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// wait reports whether pid exited within d, told by the kernel (kqueue's NOTE_EXIT) rather than by polling.
func wait(pid int, d time.Duration, watched func() error) (bool, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return false, err
	}
	defer func() { _ = unix.Close(kq) }()
	var ev unix.Kevent_t
	unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	ev.Fflags = unix.NOTE_EXIT
	if _, err := unix.Kevent(kq, []unix.Kevent_t{ev}, nil, nil); err != nil {
		if errors.Is(err, unix.ESRCH) { // already gone
			return true, nil
		}
		return false, err
	}
	if err := watched(); err != nil {
		return false, err
	}
	ts := unix.NsecToTimespec(d.Nanoseconds())
	out := make([]unix.Kevent_t, 1)
	for {
		n, err := unix.Kevent(kq, nil, out, &ts)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err == nil && n > 0, err
	}
}
