//go:build unix

package tmuxtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// failingTB is a test that the code under test sees as failed, and whose cleanups its owner runs.
type failingTB struct {
	testing.TB
	failed   bool
	logs     []string
	cleanups []func()
}

func (f *failingTB) Failed() bool    { return f.failed }
func (f *failingTB) Log(args ...any) { f.logs = append(f.logs, fmt.Sprint(args...)) }
func (f *failingTB) Logf(format string, args ...any) {
	f.logs = append(f.logs, fmt.Sprintf(format, args...))
}
func (f *failingTB) Errorf(string, ...any) {}
func (f *failingTB) Cleanup(fn func())     { f.cleanups = append(f.cleanups, fn) }
func (f *failingTB) runCleanups() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

// useSampler replaces the stack sampler with one that prints a marker naming the pid, and counts its runs.
func useSampler(t *testing.T) *int {
	t.Helper()
	old := sampler
	t.Cleanup(func() { sampler = old })
	runs := new(int)
	sampler = func(pid int) []string {
		*runs++
		return []string{"/bin/sh", "-c", `echo "sampled pid $0"`, strconv.Itoa(pid)}
	}
	return runs
}

func TestAFailedTestLogsAStackOfEachServerBeforeItIsKilled(t *testing.T) {
	tmux := needTmux(t)
	runs := useSampler(t)
	ft := &failingTB{TB: t, failed: true}
	dir := Dir(ft, "tt")
	station := startServer(t, tmux, filepath.Join(dir, "tmux.sock"))
	fleet := startServer(t, tmux, filepath.Join(dir, "work.sock"))

	ft.runCleanups()

	log := strings.Join(ft.logs, "\n")
	for _, pid := range []int{station, fleet} {
		if want := "sampled pid " + strconv.Itoa(pid); !strings.Contains(log, want) {
			t.Errorf("the failed test's log lacks %q for its server; it logged:\n%s", want, log)
		}
	}
	if *runs != 2 {
		t.Errorf("the sampler ran %d times, want once per server", *runs)
	}
}

func TestAFailedTestOnMacOSLogsWhetherAServerSpinsOrWaits(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS has a sampler")
	}
	tmux := needTmux(t)
	ft := &failingTB{TB: t, failed: true}
	dir := Dir(ft, "tt")
	pid := startServer(t, tmux, filepath.Join(dir, "tmux.sock"))

	ft.runCleanups()

	log := strings.Join(ft.logs, "\n")
	for _, want := range []string{
		`(?m)^ *PID +PPID +STAT +TIME +ELAPSED `,
		fmt.Sprintf(`(?m)^ *%d +\d+ +\S+ +[\d:.]+ +[\d:-]+ +tmux`, pid),
		`(?m)^ptys: [1-9]\d* of [1-9]\d*$`,
		`(?m)^before the stack: \S+ +[\d:.]+ +[\d:-]+ *$`,
		`(?m)^after the stack: \S+ +[\d:.]+ +[\d:-]+ *$`,
	} {
		if !regexp.MustCompile(want).MatchString(log) {
			t.Errorf("the failed test's log has no match for %q; it logged:\n%s", want, log)
		}
	}
}

func TestAPassingTestRunsNoSampler(t *testing.T) {
	tmux := needTmux(t)
	runs := useSampler(t)
	ft := &failingTB{TB: t}
	dir := Dir(ft, "tt")
	startServer(t, tmux, filepath.Join(dir, "tmux.sock"))

	ft.runCleanups()

	if *runs != 0 || len(ft.logs) != 0 {
		t.Errorf("a passing test ran the sampler %d times and logged %q, want neither", *runs, ft.logs)
	}
}

// Reap finds tmux on PATH, so a fake that leads PATH answers its kill-server.
func TestReapKillsAServerWhoseKillServerNeverAnswers(t *testing.T) {
	tmux := needTmux(t)
	dir, err := os.MkdirTemp("/tmp", "tt")
	if err != nil {
		t.Fatal(err)
	}
	// A leash, since a Reap that hangs ends in go test's timeout, which runs no defer.
	leash, err := NewLeash(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer leash.Release()
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "tmux.sock")
	pid := startServer(t, tmux, sock)
	defer func() { _ = syscallKill(pid) }()
	fake := New(t, dir)
	fake.HangCommand(sock, "kill-server")
	t.Setenv("PATH", filepath.Dir(fake.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	exit, kill := exitBound, killBound
	exitBound, killBound = 200*time.Millisecond, 200*time.Millisecond
	defer func() { exitBound, killBound = exit, kill }()

	Reap(dir)

	if !waitExit(pid, exit) {
		t.Errorf("the server (pid %d) whose kill-server never answered is still running after Reap", pid)
	}
}

func syscallKill(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }
