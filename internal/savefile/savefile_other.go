//go:build !windows

package savefile

import "os"

func rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// Open is os.Open that lets another program replace the file while it is open.
func Open(name string) (*os.File, error) { return os.Open(name) }

// ReadFile is os.ReadFile through Open.
func ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
