package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/winservice"
)

type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("read the stdin of a server nobody supervises")
	return 0, io.EOF
}

// On Windows a pending read holds up any other call on the pipe, so only the drain reader may have it.
func TestOnlyASupervisedServerTakesStdinFromEveryoneElse(t *testing.T) {
	for marker, taken := range map[string]bool{"": false, "1": true} {
		t.Setenv(winservice.SupervisedEnv, marker)
		pipe, other, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pipe.Close(); _ = other.Close() })
		std := pipe
		if got := takeStdin(&std); got != pipe {
			t.Errorf("marked %q: the reader is not the pipe", marker)
		}
		if (std != pipe) != taken {
			t.Errorf("marked %q: stdin taken %v, want %v", marker, std != pipe, taken)
		}
		// Reading the pipe itself would block.
		if taken && std != pipe {
			t.Cleanup(func() { _ = std.Close() })
			if n, err := std.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Errorf("the stdin left behind read %d, %v, want nothing", n, err)
			}
		}
	}
}

func TestAServerNobodySupervisesIgnoresItsStdin(t *testing.T) {
	t.Setenv(winservice.SupervisedEnv, "")
	ctx := supervised(unread{t}, func(time.Duration, func()) { t.Error("armed a limit") }, func(int) {})
	if ctx.Done() != nil {
		t.Error("something can end it")
	}
}

func TestASupervisedServerDrainsWhenItsStdinEndsAndIsEndedIfTheDrainHangs(t *testing.T) {
	t.Setenv(winservice.SupervisedEnv, "1")
	stdin, supervisor := io.Pipe()
	type limit struct {
		d    time.Duration
		fire func()
	}
	armed := make(chan limit, 1)
	exited := -1
	ctx := supervised(stdin, func(d time.Duration, fire func()) { armed <- limit{d, fire} }, func(code int) { exited = code })
	if _, set := os.LookupEnv(winservice.SupervisedEnv); set {
		t.Error("the programs the server starts would inherit the mark")
	}
	if ctx.Err() != nil {
		t.Fatal("ended while its supervisor still holds stdin")
	}
	_ = supervisor.Close()
	<-ctx.Done()
	l := <-armed
	if l.d != 10*time.Second {
		t.Errorf("limit on the drain = %s", l.d)
	}
	l.fire()
	if exited != 1 {
		t.Errorf("exit code = %d, want 1", exited)
	}
}

func copyOf(t *testing.T, exe string) string {
	t.Helper()
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "server.exe")
	// Windows runs it whatever the mode.
	if err := os.WriteFile(copied, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return copied
}

func TestSupervisedServerExitsCleanlyWhenItsStdinCloses(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Windows won't delete a link to a running image, and the server links its own into the data directory.
	if runtime.GOOS == "windows" {
		exe = copyOf(t, exe)
	}
	dir := t.TempDir()
	cmd := exec.Command(exe, winservice.SupervisedFlag, "--listen", "127.0.0.1:0")
	// Keeps the server's own lookups off real tools; on Windows, what it starts still gets the user's PATH.
	cmd.Env = []string{
		plainMain + "=1", winservice.SupervisedEnv + "=1",
		"HOME=" + dir, "USERPROFILE=" + dir, "PATH=" + t.TempDir(),
		"ADMIRAL_HOME=" + dir, "SystemRoot=" + os.Getenv("SystemRoot"),
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	var lines []string
	scan := bufio.NewScanner(stdout)
	running := func(l string) bool { return strings.HasPrefix(l, "Admiral is running at ") }
	for !slices.ContainsFunc(lines, running) && scan.Scan() {
		lines = append(lines, scan.Text())
	}
	if !slices.ContainsFunc(lines, running) {
		t.Fatalf("never started: %q %s", lines, stderr.String())
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		t.Errorf("after its stdin closed: %v\n%s", err, stderr.String())
	}
}
