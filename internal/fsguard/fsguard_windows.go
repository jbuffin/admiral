package fsguard

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/windows"
)

// OpenNoFollow opens nothing: there is no open here that refuses a link.
func OpenNoFollow(path string, _ int, _ os.FileMode) (*os.File, error) {
	return nil, &os.PathError{Op: "open", Path: path, Err: errors.ErrUnsupported}
}

// OpenNoFollowIn opens nothing, as OpenNoFollow does.
func OpenNoFollowIn(_ *os.Root, name string, _ int, _ os.FileMode) (*os.File, error) {
	return OpenNoFollow(name, 0, 0)
}

// OwnedBy is false: a file's owner cannot be read from its FileInfo here.
func OwnedBy(os.FileInfo, int) bool { return false }

// Lock holds f exclusively against other processes until unlock or f is closed.
func Lock(f *os.File) (unlock func(), err error) {
	h, at := windows.Handle(f.Fd()), new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, math.MaxUint32, math.MaxUint32, at); err != nil {
		return nil, err
	}
	return func() { _ = windows.UnlockFileEx(h, 0, math.MaxUint32, math.MaxUint32, at) }, nil
}
