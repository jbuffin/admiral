// Package savefile replaces the files Admiral saves, and opens them so that a save can replace them.
package savefile

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

// Clock times the wait between rename attempts.
type Clock interface {
	Now() time.Time
	Sleep(time.Duration)
}

type realClock struct{}

func (realClock) Now() time.Time        { return time.Now() }
func (realClock) Sleep(d time.Duration) { time.Sleep(d) }

// Options is what differs between one save and another. The zero value writes mode 0600 with no fsync on the real clock.
type Options struct {
	Mode  fs.FileMode // applied exactly, whatever the umask; zero is 0600
	Sync  bool
	Clock Clock
}

// Write replaces path through a dot-prefixed temp file beside it. It does not follow a link at path or make directories.
func Write(path string, data []byte, o Options) error {
	unlock := forkLock(o.Mode)
	// Short, and without the target's name, so a long name stays under the limit.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".save-*.tmp")
	if err != nil {
		unlock()
		return err
	}
	err = fill(tmp, data, o)
	unlock()
	if err == nil {
		err = Rename(tmp.Name(), path, o.Clock)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// WriteIn is Write for a name inside root.
func WriteIn(root *os.Root, name string, data []byte, o Options) error {
	tmp := filepath.Join(filepath.Dir(name), ".save-"+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
	unlock := forkLock(o.Mode)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		unlock()
		return err
	}
	err = fill(f, data, o)
	unlock()
	if err == nil {
		err = RenameIn(root, tmp, name, o.Clock)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

// A process forked while an executable is open for writing inherits it, and running that file then fails as busy.
func forkLock(mode fs.FileMode) (unlock func()) {
	if mode&0o111 == 0 {
		return func() {}
	}
	syscall.ForkLock.RLock()
	return syscall.ForkLock.RUnlock
}

// fill writes and closes f, since Windows cannot rename a file that is still open.
func fill(f *os.File, data []byte, o Options) error {
	mode := o.Mode
	if mode == 0 {
		mode = 0o600
	}
	_, err := f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil && o.Sync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Rename replaces newpath with oldpath, which is in the same directory. A nil clk is the real clock.
func Rename(oldpath, newpath string, clk Clock) error {
	return retry(runtime.GOOS, clk, func() error { return rename(oldpath, newpath) })
}

// RenameIn is Rename for two names inside root.
func RenameIn(root *os.Root, oldname, newname string, clk Clock) error {
	return retry(runtime.GOOS, clk, func() error { return root.Rename(oldname, newname) })
}

// Windows error codes for a file another program holds open without sharing delete.
const (
	errAccessDenied     syscall.Errno = 5
	errSharingViolation syscall.Errno = 32
)

// retry runs op again, for about two seconds, while it fails because another program on Windows holds the file.
func retry(goos string, clk Clock, op func() error) error {
	err := op()
	if err == nil || goos != "windows" {
		return err
	}
	if clk == nil {
		clk = realClock{}
	}
	for start := clk.Now(); errors.Is(err, errAccessDenied) || errors.Is(err, errSharingViolation); err = op() {
		if clk.Now().Sub(start) >= 2*time.Second {
			break
		}
		clk.Sleep(20 * time.Millisecond)
	}
	return err
}
