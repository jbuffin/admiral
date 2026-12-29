package capabilities

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

func fakeHarness(t *testing.T, script string, env map[string]string) config.Fleet {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	testexe.Write(t, path, "#!/bin/sh\n"+script+"\n")
	return config.Fleet{Key: "work", Harnesses: []config.Harness{
		{Name: "claude", Executable: path, Found: true, Env: env},
	}}
}

func TestDetectVersionReturnsTheTrimmedOutput(t *testing.T) {
	f := fakeHarness(t, `[ "$1" = "--version" ] && echo "  2.1.300 (Claude Code)  "`, nil)
	got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second)
	if err != nil || got != "2.1.300 (Claude Code)" {
		t.Errorf("DetectVersion = %q, %v", got, err)
	}
}

func TestDetectVersionRunsUnderTheHarnessEnv(t *testing.T) {
	f := fakeHarness(t, `echo "$FAKE_CLAUDE_VERSION"`, map[string]string{"FAKE_CLAUDE_VERSION": "9.9.9"})
	got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second)
	if err != nil || got != "9.9.9" {
		t.Errorf("DetectVersion = %q, %v", got, err)
	}
}

func TestDetectVersionNonzeroExitIsAnError(t *testing.T) {
	f := fakeHarness(t, `echo 2.1.300; exit 3`, nil)
	if got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second); err == nil {
		t.Errorf("DetectVersion = %q, nil; want an error", got)
	}
}

func TestDetectVersionEmptyOutputIsAnError(t *testing.T) {
	f := fakeHarness(t, `true`, nil)
	if got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second); err == nil {
		t.Errorf("DetectVersion = %q, nil; want an error, not an empty version", got)
	}
}

func TestDetectVersionMissingExecutableIsAnError(t *testing.T) {
	f := config.Fleet{Key: "work", Harnesses: []config.Harness{
		{Name: "claude", Executable: filepath.Join(t.TempDir(), "gone"), Found: true},
	}}
	if got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second); err == nil {
		t.Errorf("DetectVersion = %q, nil; want an error", got)
	}
}

func TestDetectVersionHarnessNotInFleetIsAnError(t *testing.T) {
	f := fakeHarness(t, `echo 1.0`, nil)
	if got, err := DetectVersion(context.Background(), f, "codex", 5*time.Second); err == nil {
		t.Errorf("DetectVersion = %q, nil; want an error", got)
	}
}

func TestDetectVersionTimeoutIsAnError(t *testing.T) {
	f := fakeHarness(t, `exec sleep 30`, nil)
	start := time.Now()
	got, err := DetectVersion(context.Background(), f, "claude", 200*time.Millisecond)
	if err == nil {
		t.Errorf("DetectVersion = %q, nil; want a timeout error", got)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v; the timeout did not stop the process", d)
	}
}

func TestDetectVersionTimeoutKillsDescendants(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "child.pid")
	if err := mkfifo(fifo, 0o600); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no fifo here:", err)
	} else if err != nil {
		t.Fatal(err)
	}
	// The script and its child both hold fd 3, so the FIFO reaches EOF only once both are dead.
	f := fakeHarness(t, `exec 3>"$PID_FIFO"
sleep 30 &
echo $! >&3
wait`, map[string]string{"PID_FIFO": fifo})

	// Held until the first line, so the reader opens at once: macOS can leave one asleep in open.
	hold, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	r, err := os.OpenFile(fifo, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}

	pids, gone := make(chan string, 1), make(chan error, 1)
	go func() {
		defer r.Close()
		br := bufio.NewReader(r)
		line, err := br.ReadString('\n')
		if err != nil {
			gone <- err
			return
		}
		// Without this the reader never reaches EOF.
		_ = hold.Close()
		pids <- line
		_, err = io.Copy(io.Discard, br)
		gone <- err
	}()

	// Canceling the parent takes the timeout's kill path, but only once the child is known to run.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := DetectVersion(ctx, f, "claude", time.Minute)
		done <- err
	}()

	var line string
	select {
	case line = <-pids:
	case err := <-done:
		t.Fatalf("DetectVersion returned before the child started: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("want a canceled error")
	}
	select {
	case err := <-gone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		_ = childproc.KillPID(pid)
		t.Fatalf("child %d outlived the cancel", pid)
	}
}

func TestDetectVersionUsesTheFirstLine(t *testing.T) {
	f := fakeHarness(t, `printf '\n2.1.300 (Claude Code)\nUpdate available: 2.2.0\n'`, nil)
	got, err := DetectVersion(context.Background(), f, "claude", 5*time.Second)
	if err != nil || got != "2.1.300 (Claude Code)" {
		t.Errorf("DetectVersion = %q, %v", got, err)
	}
}

func TestDetectVersionErrorCarriesStderr(t *testing.T) {
	f := fakeHarness(t, `echo "boom: not logged in" >&2; exit 2`, nil)
	_, err := DetectVersion(context.Background(), f, "claude", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "boom: not logged in") {
		t.Errorf("err = %v, want the stderr line", err)
	}
}
