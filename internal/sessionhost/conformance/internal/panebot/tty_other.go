//go:build !darwin && !linux && !windows

package main

import (
	"fmt"
	"os"
)

// No terminal mode is written for this system, so a Terminal tier fails here by name.
func terminal(string, string) {
	fmt.Fprintln(os.Stderr, "panebot: -tty is not implemented on this system")
	os.Exit(2)
}
