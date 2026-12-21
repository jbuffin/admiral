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

// sampler is the command that takes a stack of a tmux server, as an argv, or nil where the platform has none: only
// macOS ships a sampler that needs neither root nor a debugger the runners lack.
var sampler = func(pid int) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []string{"sample", strconv.Itoa(pid), "1", "-file", "/dev/stdout"} // or sample also writes a file in /tmp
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
