// Package childenv is the environment the children Admiral starts get.
package childenv

import (
	"os"
	"runtime"
)

var (
	goos   = runtime.GOOS
	source func() []string
)

// Base is the environment a child starts from, before what its caller adds; it is read again for every child.
func Base() []string {
	if source != nil {
		return source()
	}
	return compose(goos, false, os.Environ(), nil)
}

// Serve is for the server only: a command a person runs keeps their terminal's environment.
func Serve() (restore func()) { return func() {} }

// Use replaces what Base answers until restore runs; for tests.
func Use(f func() []string) (restore func()) {
	old := source
	source = f
	return func() { source = old }
}

// SetGOOS pins whose rules names are matched by until restore runs; for tests.
func SetGOOS(s string) (restore func()) {
	old := goos
	goos = s
	return func() { goos = old }
}

// compose is Base for a system, given the process's environment and a way to read a fresh block.
func compose(goos string, server bool, process []string, fresh func() ([]string, error)) []string {
	return process
}
