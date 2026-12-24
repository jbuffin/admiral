package conptyhost

import (
	"errors"

	"golang.org/x/sys/windows"
)

// closedByProgram says whether a write failed because the program closed its end of the pipe.
func closedByProgram(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA)
}
