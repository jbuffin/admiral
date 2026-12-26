//go:build unix

package tmuxtest

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
)

// darwinSampler tells a spin in the kernel (CPU time near the elapsed time) from a wait (almost none), which a stack
// alone can't. The kernel's log is last because it is the slowest to read, so a sampler cut off there keeps the rest.
const darwinSampler = `ps -axo pid,ppid,stat,time,etime,ucomm | awk 'NR == 1 || $6 == "tmux"'
echo "ptys: $(ls /dev | grep -c '^ttys[0-9][0-9][0-9]$') of $(sysctl -n kern.tty.ptmx_max)"
sample "$0" 1 -file /dev/stdout # or sample also writes a file in /tmp
exec /usr/bin/log show --last 2m --style compact --predicate 'process == "kernel" AND eventMessage CONTAINS "ptmx_get_ioctl"'`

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
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.WaitDelay = exitBound
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		cancel()
		t.Logf("stack of tmux server %s (sampler: %v):\n%s\nsampler stderr: %s", p, err, out.String(), errOut.String())
	}
}
