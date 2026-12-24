//go:build !windows

package conptyhost

import (
	"errors"
	"syscall"
)

// closedByProgram says whether a write failed because the program closed its end of the pipe.
func closedByProgram(err error) bool { return errors.Is(err, syscall.EPIPE) }
