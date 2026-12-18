// Package proctree tells whether processes belong to another's process tree.
package proctree

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// DescendsFrom is true when pids is not empty and each is root or has it among its ancestors.
func DescendsFrom(pids []int, root int, parent func(int) (int, bool)) bool {
	if len(pids) == 0 || root <= 1 {
		return false
	}
	for _, pid := range pids {
		ok := false
		for hops := 0; hops < 64 && pid > 1; hops++ {
			if pid == root {
				ok = true
				break
			}
			var found bool
			if pid, found = parent(pid); !found {
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Parent reads a process's parent from ps, for DescendsFrom.
func Parent(ctx context.Context) func(int) (int, bool) {
	return func(pid int) (int, bool) {
		out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		return n, err == nil && perr == nil
	}
}
