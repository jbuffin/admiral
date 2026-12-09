//go:build !e2e

package main

import (
	"os/exec"

	"github.com/jbuffin/admiral/internal/update"
)

// findBrew looks brew up on Admiral's PATH, then at the usual Homebrew prefixes.
func findBrew() (string, bool) { return update.FindBrew(exec.LookPath, update.Exists) }

// restartEnv is the environment the restarted Admiral runs with.
func restartEnv(env []string) []string { return env }
