//go:build !windows

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal is false for /dev/null and pipes, which launchd jobs and tests have.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), getTermios)
	return err == nil
}
