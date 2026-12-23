package fsguard

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// OpenNoFollow is os.OpenFile that never opens through a link: a link at the last part gets ELOOP, as on Unix.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	// An os.Root open shares delete, which os.OpenFile does not, so the file can be replaced while it is open.
	var f *os.File
	root, err := os.OpenRoot(filepath.Dir(path))
	if err == nil {
		defer func() { _ = root.Close() }()
		f, err = OpenNoFollowIn(root, filepath.Base(path), flag, perm)
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		pe.Path = path
	}
	return f, err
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

// IsLink reports whether fi, from an Lstat, is any reparse point: a junction has no ModeSymlink.
func IsLink(fi os.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return fi.Mode()&os.ModeSymlink != 0 || ok && d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// OwnedBy is false: the owner check on Windows is not built yet.
func OwnedBy(os.FileInfo, int) bool { return false }

// Lock holds f exclusively against other processes until unlock or f is closed.
func Lock(f *os.File) (unlock func(), err error) {
	h, at := windows.Handle(f.Fd()), new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, math.MaxUint32, math.MaxUint32, at); err != nil {
		return nil, err
	}
	return func() { _ = windows.UnlockFileEx(h, 0, math.MaxUint32, math.MaxUint32, at) }, nil
}
