//go:build !darwin && !linux

package main

import (
	"fmt"
	"os"
)

// The ConPTY host's console modes are not written yet, so its Terminal tier fails here by name.
func terminal(string, string) {
	fmt.Fprintln(os.Stderr, "panebot: -tty is not implemented on this system")
	os.Exit(2)
}
