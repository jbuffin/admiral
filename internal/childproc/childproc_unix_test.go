//go:build unix

// Process groups: what ends a tree, what leaves it alone, and which signals reach it.
package childproc_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/childproc"
)

// fd 3 because sh gives a background command /dev/null as stdin.
const grandchild = `exec 3<&0
sh -c 'echo $$ >"$PIDFILE"; echo ready >&2; while read x; do echo pong >&2; done' <&3 &
`

const (
	parentWaits  = grandchild + "wait"
	parentLeaves = grandchild // exits 0 with the grandchild still running
)

// trapping makes the shell and its grandchild each report the signal sig and exit.
func trapping(sig string) string {
	return `exec 3<&0
trap 'echo parent >&2; exit 0' ` + sig + `
sh -c 'trap "echo child >&2; exit 0" ` + sig + `; echo $$ >"$PIDFILE"; exec 4<&0
{ echo ready >&2; exec cat >/dev/null; } <&4 & wait' <&3 &
wait`
}

func start(t *testing.T, cmd *exec.Cmd) (*tree, *childproc.Tree) {
	t.Helper()
	p := newTree(t, cmd)
	proc := childproc.New(cmd)
	if err := proc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	p.closeChildEnds()
	return p, proc
}

func TestKillEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentWaits)
	p, proc := start(t, cmd)
	p.ready()
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	expectKilled(t, wait(t, cmd))
	p.expectGone()
}

func expectKilled(t *testing.T, err error) {
	t.Helper()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL {
			return
		}
	}
	t.Errorf("Wait = %v, want the command killed by SIGKILL", err)
}

func TestCanceledContextEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", parentWaits)
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	cancel()
	expectKilled(t, wait(t, cmd))
	p.expectGone()
}

func TestPlainCommandGetsNoCancel(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", "exit 0")
	proc := childproc.New(cmd)
	if cmd.Cancel != nil {
		t.Error("New installed a Cancel on a command with no context")
	}
	if err := proc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proc.Close()
	if err := wait(t, cmd); err != nil {
		t.Errorf("Wait = %v", err)
	}
}

func TestKillAfterWaitEndsWhatTheCommandLeftBehind(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentLeaves)
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	if err := wait(t, cmd); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	p.expectAlive()
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	p.expectGone()
}

func TestCloseKillsNothingAndKillAfterCloseDoesNothing(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentWaits)
	p, proc := start(t, cmd)
	p.ready()
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	p.expectAlive()
	_ = proc.Kill()
	p.expectAlive()
}

func TestKillIsSafeConcurrentlyAndRepeatedly(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentWaits)
	p, proc := start(t, cmd)
	p.ready()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = proc.Kill()
		}()
	}
	expectKilled(t, wait(t, cmd))
	wg.Wait()
	p.expectGone()
	_ = proc.Kill()
	if err := proc.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	_ = proc.Kill()
}

func TestRunReturnsTheCommandsExit(t *testing.T) {
	t.Parallel()
	run := func(cmd *exec.Cmd) error {
		return within(t, "Run", childproc.New(cmd).Run)
	}
	if err := run(exec.Command("sh", "-c", "exit 0")); err != nil {
		t.Errorf("exit 0: Run = %v", err)
	}
	var ee *exec.ExitError
	if err := run(exec.Command("sh", "-c", "exit 3")); !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Errorf("exit 3: Run = %v, want exit status 3", err)
	}
}

func TestCommandThatCannotStart(t *testing.T) {
	t.Parallel()
	proc := childproc.New(exec.Command("/nonexistent/admiral-childproc"))
	if err := proc.Start(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Start = %v, want a not-exist error", err)
	}
	_ = proc.Kill() // nothing started, so there is no group to signal
	if err := proc.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := childproc.New(exec.Command("/nonexistent/admiral-childproc")).Run(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Run = %v, want a not-exist error", err)
	}
}

func TestRunLeavesABackgroundChildAndClosesTheTree(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentLeaves)
	p := newTree(t, cmd)
	proc := childproc.New(cmd)
	if err := within(t, "Run", proc.Run); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p.closeChildEnds()
	p.ready()
	p.expectAlive()
	_ = proc.Kill() // Run closed the tree, so this does nothing
	p.expectAlive()
}

// The status line tells a held-open stdout apart from a failed command by this error.
func TestRunPassesOnWaitDelayWithoutKillingWhatHoldsStdout(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentLeaves)
	p := newTree(t, cmd)
	cmd.Stdout = &bytes.Buffer{}
	cmd.WaitDelay = 10 * time.Millisecond
	if err := within(t, "Run", childproc.New(cmd).Run); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("Run = %v, want exec.ErrWaitDelay", err)
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
		t.Errorf("ProcessState = %v, want a successful exit", cmd.ProcessState)
	}
	p.closeChildEnds()
	p.ready()
	p.expectAlive()
}

func TestStopSendsSIGTERMToTheWholeGroup(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", trapping("TERM"))
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	if err := proc.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	p.expect("parent", "child")
	p.expectGone()
	if err := wait(t, cmd); err != nil {
		t.Errorf("Wait = %v, want the shell's own exit 0 from its trap", err)
	}
}

func TestSignalReachesTheWholeGroup(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", trapping("USR1"))
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	if err := proc.Signal(syscall.SIGUSR1); err != nil {
		t.Fatalf("Signal: %v", err)
	}
	p.expect("parent", "child")
	p.expectGone()
}

func TestAliveCountsAZombieUntilItIsReaped(t *testing.T) {
	t.Parallel()
	if !childproc.Alive(os.Getpid()) {
		t.Error("Alive(own pid) = false")
	}
	exits := make(chan os.Signal, 1)
	signal.Notify(exits, syscall.SIGCHLD)
	defer signal.Stop(exits)
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	ctx := testCtx(t)
	for {
		select {
		case <-exits:
		case <-ctx.Done():
			t.Fatal("the child never became a zombie")
		}
		out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
			break
		}
	}
	if !childproc.Alive(pid) {
		t.Error("Alive(zombie) = false")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if childproc.Alive(pid) {
		t.Error("Alive(reaped pid) = true")
	}
	if err := childproc.KillPID(pid); err == nil {
		t.Error("KillPID(reaped pid) = nil, want an error")
	}
}

func TestAliveIsFalseForAProcessWeMayNotSignal(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root may signal every process")
	}
	if childproc.Alive(1) {
		t.Error("Alive(1) = true, want EPERM to count as not alive")
	}
}

func TestKillPIDEndsOnlyThatProcess(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", parentWaits)
	p := newTree(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p.closeChildEnds()
	p.ready()
	if err := childproc.KillPID(cmd.Process.Pid); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	expectKilled(t, wait(t, cmd))
	p.expectAlive()
}
