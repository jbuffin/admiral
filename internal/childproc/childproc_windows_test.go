//go:build windows

// Job objects: what ends a tree, and what KeepOnClose lets survive Close.
package childproc_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"testing"

	"github.com/jbuffin/admiral/internal/childproc"
)

const roleVar = "CHILDPROC_TEST_ROLE"

// Windows has no sh, so the test binary plays the command and its grandchild.
func TestMain(m *testing.M) {
	switch role := os.Getenv(roleVar); role {
	case "waits", "leaves":
		cmd := helper("child")
		cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if role == "waits" {
			_ = cmd.Wait()
		}
		os.Exit(0)
	case "child":
		if err := os.WriteFile(os.Getenv("PIDFILE"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "ready")
		for s := bufio.NewScanner(os.Stdin); s.Scan(); {
			fmt.Fprintln(os.Stderr, "pong")
		}
		os.Exit(0)
	// Not in init: Go holds a console break until package init is done.
	case "breakable", "ignores-break":
		broke := make(chan os.Signal, 8)
		signal.Notify(broke, os.Interrupt)
		if err := os.WriteFile(os.Getenv("PIDFILE"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "ready")
		if role == "breakable" {
			<-broke
			fmt.Fprintln(os.Stderr, "broke")
			os.Exit(0)
		}
		for s := bufio.NewScanner(os.Stdin); s.Scan(); {
			fmt.Fprintln(os.Stderr, "pong")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helper(role string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), roleVar+"="+role)
	return cmd
}

func helperContext(ctx context.Context, role string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), roleVar+"="+role)
	return cmd
}

func start(t *testing.T, cmd *exec.Cmd, opts ...childproc.Option) (*tree, *childproc.Tree) {
	t.Helper()
	p := newTree(t, cmd)
	proc := childproc.New(cmd, opts...)
	if err := proc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	p.closeChildEnds()
	return p, proc
}

func TestKillEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	cmd := helper("waits")
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if err := wait(t, cmd); err == nil {
		t.Error("Wait = nil for a killed command")
	}
	p.expectGone()
}

func TestCloseEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	cmd := helper("waits")
	p, proc := start(t, cmd)
	p.ready()
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = wait(t, cmd)
	p.expectGone()
}

func TestRunEndsWhatTheCommandLeftBehind(t *testing.T) {
	t.Parallel()
	cmd := helper("leaves")
	p := newTree(t, cmd)
	if err := within(t, "Run", childproc.New(cmd).Run); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p.closeChildEnds()
	p.expectGone()
}

func TestCanceledContextEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := helperContext(ctx, "waits")
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	cancel()
	if err := wait(t, cmd); err == nil {
		t.Error("Wait = nil for a canceled command")
	}
	p.expectGone()
}

func TestKeepOnCloseLeavesWhatTheCommandLeftBehind(t *testing.T) {
	t.Parallel()
	cmd := helper("leaves")
	p := newTree(t, cmd)
	proc := childproc.New(cmd, childproc.KeepOnClose())
	if err := within(t, "Run", proc.Run); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p.closeChildEnds()
	p.ready()
	p.expectAlive()
	_ = proc.Kill() // Run closed the job object, so this does nothing
	p.expectAlive()
}

func TestKeepOnCloseTreeIsEndedByCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := helperContext(ctx, "waits")
	p, proc := start(t, cmd, childproc.KeepOnClose())
	defer proc.Close()
	p.ready()
	cancel()
	if err := wait(t, cmd); err == nil {
		t.Error("Wait = nil for a canceled command")
	}
	p.expectGone()
}

func TestStopIsUnsupported(t *testing.T) {
	t.Parallel()
	cmd := helper("waits")
	p, proc := start(t, cmd)
	defer proc.Close()
	p.ready()
	if err := proc.Stop(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Stop = %v, want errors.ErrUnsupported", err)
	}
	p.expectAlive()
}

func TestAliveAndKillPID(t *testing.T) {
	t.Parallel()
	if !childproc.Alive(os.Getpid()) {
		t.Error("Alive(own pid) = false")
	}
	cmd := helper("waits")
	p := newTree(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p.closeChildEnds()
	p.ready()
	pid := cmd.Process.Pid
	if !childproc.Alive(pid) {
		t.Error("Alive(running) = false")
	}
	if err := childproc.KillPID(pid); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	if err := wait(t, cmd); err == nil {
		t.Error("Wait = nil for a killed command")
	}
	if childproc.Alive(pid) {
		t.Error("Alive(reaped pid) = true")
	}
	p.expectAlive() // only that one process was killed
}
