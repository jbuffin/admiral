//go:build !windows

package savefile

import (
	"os"
	"syscall"
)

func rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// OpenNonblock is Open that returns at once on a FIFO with no writer.
func OpenNonblock(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// Open is os.Open that lets another program replace the file while it is open.
func Open(name string) (*os.File, error) { return os.Open(name) }

// ReadFile is os.ReadFile through Open.
func ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
