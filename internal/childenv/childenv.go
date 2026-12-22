// Package childenv is the environment the children Admiral starts get.
package childenv

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
)

var (
	mu     sync.Mutex
	goos   = runtime.GOOS
	source func() []string
)

func current() (string, func() []string) {
	mu.Lock()
	defer mu.Unlock()
	return goos, source
}

// Base is the environment a child starts from, before what its caller adds; it is read again for every child.
func Base() []string {
	system, from := current()
	if from != nil {
		return from()
	}
	return compose(system, false, os.Environ(), nil)
}

// Serve is for the server only: a command a person runs keeps their terminal's environment.
func Serve() (restore func(), err error) {
	system, _ := current()
	return serve(system, freshBlock, log.Printf)
}

func serve(system string, windows func() ([]string, error), logf func(string, ...any)) (func(), error) {
	// A child given an empty block would have no PATH or SystemRoot.
	read := func() ([]string, error) {
		block, err := windows()
		if err == nil && len(block) == 0 {
			err = errors.New("it is empty")
		}
		return block, err
	}
	last := &lastGood{read: read, logf: logf}
	if system == "windows" {
		// Without a first block there is nothing to fall back on.
		block, err := read()
		if err != nil {
			return func() {}, fmt.Errorf("could not read Windows' environment block for the programs Admiral starts: %w", err)
		}
		last.block = block
	}
	return Use(func() []string { return compose(system, true, os.Environ(), last.fresh) }), nil
}

// lastGood answers with the newest block Windows gave, and logs once per run of failures.
type lastGood struct {
	read func() ([]string, error)
	logf func(string, ...any)

	mu      sync.Mutex
	block   []string
	failing bool
}

func (l *lastGood) fresh() ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	block, err := l.read()
	if err != nil {
		if !l.failing {
			l.logf("admiral: could not read Windows' environment block, so programs get the last one read: %v", err)
		}
		l.failing = true
		return l.block, nil
	}
	l.block, l.failing = block, false
	return block, nil
}

// Use replaces what Base answers until restore runs; for tests.
func Use(f func() []string) (restore func()) {
	mu.Lock()
	defer mu.Unlock()
	old := source
	source = f
	return func() {
		mu.Lock()
		defer mu.Unlock()
		source = old
	}
}

// SetGOOS pins whose rules names are matched by until restore runs; for tests.
func SetGOOS(s string) (restore func()) {
	mu.Lock()
	defer mu.Unlock()
	old := goos
	goos = s
	return func() {
		mu.Lock()
		defer mu.Unlock()
		goos = old
	}
}

// compose is Base for a system, given the process's environment and a way to read a fresh block.
func compose(goos string, server bool, process []string, fresh func() ([]string, error)) []string {
	if goos != "windows" || !server {
		return process
	}
	// Never nil, which exec reads as "inherit the server's"; a copy, as callers change it.
	block, _ := fresh()
	env := append([]string{}, block...)
	for _, name := range []string{"ADMIRAL_HOME", "ADMIRAL_PORT"} {
		for _, kv := range process {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
				env = slices.DeleteFunc(env, func(kv string) bool {
					k, _, _ := strings.Cut(kv, "=")
					return strings.EqualFold(k, name)
				})
				env = append(env, name+"="+v)
			}
		}
	}
	return env
}
