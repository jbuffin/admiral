package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// isTerminal is false for NUL and pipes, which scheduled tasks and tests have.
func isTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
