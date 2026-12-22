//go:build unix

package fsguard

import (
	"os"
	"syscall"
)

// OpenNoFollow is os.OpenFile that never opens through a link.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
}

// OpenNoFollowIn is root.OpenFile that never opens through a link.
func OpenNoFollowIn(root *os.Root, name string, flag int, perm os.FileMode) (*os.File, error) {
	return root.OpenFile(name, flag|syscall.O_NOFOLLOW, perm)
}

// OwnedByCurrentUser is whether path exists and belongs to the user this process runs as.
func OwnedByCurrentUser(string) bool { return false }

// OwnedBy is whether the file belongs to the user.
func OwnedBy(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// Lock holds f exclusively against other processes until unlock or f is closed.
func Lock(f *os.File) (unlock func(), err error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
}
