//go:build !windows

package cli

import "os/exec"

// Elsewhere a program gets its arguments as they are.
func keepArgsForGitBash(*exec.Cmd) {}
