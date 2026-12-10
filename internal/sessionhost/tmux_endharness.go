//go:build !windows

package sessionhost

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// endHarness is EndHarness over how to read the pane's process and how to note why; pane only names it in an error.
func endHarness(ctx context.Context, grace time.Duration, panePID func() (pid int, dead bool, err error), note func() error, pane string) error {
	pid, dead, err := panePID()
	if err != nil {
		return err
	}
	if dead {
		return ErrPaneDead
	}
	if pid <= 1 {
		return fmt.Errorf("pane %s has pid %d", pane, pid)
	}
	if err := note(); err != nil {
		return err
	}
	// a child in its own group still has the leader as an ancestor, so the tree is read before TERM
	tree := descendants(pid)
	signal := func(sig syscall.Signal) (first error) {
		for _, target := range append([]int{-pid}, tree...) {
			if err := syscall.Kill(target, sig); err != nil && err != syscall.ESRCH && first == nil {
				first = err
			}
		}
		return first
	}
	if err := signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if _, dead, err := panePID(); err != nil || dead {
			if err != nil {
				return err
			}
			break
		}
	}
	return signal(syscall.SIGKILL)
}

// descendants is the pids below root, read from the process table.
func descendants(root int) []int {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		p, e1 := strconv.Atoi(f[0])
		pp, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil {
			children[pp] = append(children[pp], p)
		}
	}
	var tree []int
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		for _, c := range children[queue[0]] {
			tree = append(tree, c)
			queue = append(queue, c)
		}
	}
	return tree
}
