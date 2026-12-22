// Package savefile replaces the files Admiral saves, and opens them so that a save can replace them.
package savefile

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

var errNotImplemented = errors.New("savefile: not implemented")

// Clock times the wait between rename attempts.
type Clock interface {
	Now() time.Time
	Sleep(time.Duration)
}

// Options is what differs between one save and another. The zero value writes mode 0600 with no fsync on the real clock.
type Options struct {
	Mode  fs.FileMode // applied exactly, whatever the umask; zero is 0600
	Sync  bool
	Clock Clock
}

// Write replaces path through a dot-prefixed temp file beside it. It does not follow a link at path or make directories.
func Write(path string, data []byte, o Options) error { return errNotImplemented }

// WriteIn is Write for a name inside root.
func WriteIn(root *os.Root, name string, data []byte, o Options) error { return errNotImplemented }

// Rename replaces newpath with oldpath, which is in the same directory. A nil clk is the real clock.
func Rename(oldpath, newpath string, clk Clock) error { return errNotImplemented }

// RenameIn is Rename for two names inside root.
func RenameIn(root *os.Root, oldname, newname string, clk Clock) error { return errNotImplemented }

// Open is os.Open that lets another program replace the file while it is open.
func Open(name string) (*os.File, error) { return nil, errNotImplemented }

// ReadFile is os.ReadFile through Open.
func ReadFile(name string) ([]byte, error) { return nil, errNotImplemented }

// retry runs op again, for about two seconds, while it fails because another program on Windows holds the file.
func retry(goos string, clk Clock, op func() error) error { return errNotImplemented }
