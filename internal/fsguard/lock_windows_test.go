package fsguard

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/windows"
)

// tryLock reports whether f's lock was free, and releases it again if it was.
func tryLock(f *os.File) (bool, error) {
	h, at := windows.Handle(f.Fd()), new(windows.Overlapped)
	err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, math.MaxUint32, math.MaxUint32, at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, windows.UnlockFileEx(h, 0, math.MaxUint32, math.MaxUint32, at)
}
