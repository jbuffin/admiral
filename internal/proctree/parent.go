//go:build !windows

package proctree

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// Parent reads a process's parent from ps, for DescendsFrom.
func Parent(ctx context.Context) func(int) (int, bool) {
	return func(pid int) (int, bool) {
		out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		return n, err == nil && perr == nil
	}
}
