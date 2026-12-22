package fsguard

import (
	"errors"
	"math"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// OpenNoFollow is os.OpenFile that never opens through a link: a link at the last part gets ELOOP, as on Unix.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|syscall.FILE_FLAG_OPEN_REPARSE_POINT, perm)
	return refuseLink(f, err, path)
}

// OpenNoFollowIn is root.OpenFile that never opens through a link.
func OpenNoFollowIn(root *os.Root, name string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := root.OpenFile(name, flag|syscall.FILE_FLAG_OPEN_REPARSE_POINT, perm)
	return refuseLink(f, err, name)
}

// refuseLink closes f when its own handle is a reparse point, so no check separates from the open.
func refuseLink(f *os.File, err error, name string) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: name, Err: syscall.ELOOP}
	}
	return f, nil
}

// OwnedBy is false: the owner check on Windows is not built yet.
func OwnedBy(os.FileInfo, int) bool { return false }

// lookupOwner reads the owner of path; a var so tests can name another user.
var lookupOwner = func(string) (*windows.SID, error) { return nil, errors.ErrUnsupported }

// OwnedByCurrentUser is whether path exists and belongs to the user this process runs as.
func OwnedByCurrentUser(string) bool { return false }

// Lock holds f exclusively against other processes until unlock or f is closed.
func Lock(f *os.File) (unlock func(), err error) {
	h, at := windows.Handle(f.Fd()), new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, math.MaxUint32, math.MaxUint32, at); err != nil {
		return nil, err
	}
	return func() { _ = windows.UnlockFileEx(h, 0, math.MaxUint32, math.MaxUint32, at) }, nil
}
