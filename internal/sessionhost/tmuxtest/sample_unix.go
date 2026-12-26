//go:build unix

package tmuxtest

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"testing"
)

// darwinSampler reads the server's CPU time on both sides of the stack: it grows with the elapsed time in a spin and
// hardly at all in a wait. The pty count and the kernel's log follow because they matter least, so a sampler cut off in
// them keeps the rest. The log covers the whole machine and may miss messages, so finding none rules nothing out.
const darwinSampler = `ps -axo pid,ppid,stat,time,etime,ucomm | awk 'NR == 1 || $6 == "tmux"'
echo "before the stack: $(ps -o stat=,time=,etime= -p "$0")"
sample "$0" 1 -file /dev/stdout # or sample also writes a file in /tmp
echo "after the stack: $(ps -o stat=,time=,etime= -p "$0")"
echo "ptys: $(ls /dev | grep -c '^ttys[0-9][0-9][0-9]$') of $(sysctl -n kern.tty.ptmx_max)"
echo "kernel messages about ptys, from any process:"
exec /usr/bin/log show --last 2m --style compact --predicate 'process == "kernel" AND (eventMessage CONTAINS "ptmx_get_ioctl" OR eventMessage CONTAINS "name slot allocation failed")'`

// sampler is the command that takes a stack of a tmux server, as an argv, or nil where the platform has none: only
// macOS ships a sampler that needs neither root nor a debugger the runners lack.
var sampler = func(pid int) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []string{"/bin/sh", "-c", darwinSampler, strconv.Itoa(pid)}
}

// killBound is how long Reap waits for a server to answer kill-server before it falls back to a signal.
var killBound = exitBound

// sample logs a stack of each tmux server under dir, so a failed test shows where a server that stopped answering is
// stuck. The sampler's stderr and exit status are logged too, since macOS can refuse it.
func sample(t testing.TB, dir string) {
	for _, p := range Survivors(dir) {
		argv := sampler(p.Pid)
		if argv == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), exitBound)
		out, errOut, err := runSampler(ctx, argv)
		cancel()
		t.Logf("stack of tmux server %s (sampler: %v):\n%s\nsampler stderr: %s", p, err, out, errOut)
	}
}

// runSampler runs argv in a process group of its own and kills the whole group when ctx ends.
func runSampler(ctx context.Context, argv []string) (stdout, stderr string, err error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// Once the leader has been waited on, its number may be another group's.
		if err := cmd.Process.Kill(); err != nil {
			return err
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return nil
	}
	cmd.WaitDelay = exitBound
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}
