//go:build unix

package ships

import (
	"syscall"
	"testing"
)

func mkfifo(path string, mode uint32) error { return syscall.Mkfifo(path, mode) }

func needFifo(*testing.T) {}
