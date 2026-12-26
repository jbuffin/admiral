package main

import (
	"bufio"
	"fmt"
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

// runsFile is where the fake server counts its runs; it exits with 3 the first time and 0 after.
const runsFile = "FAKE_SERVER_RUNS"

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) != "admiral.exe" {
		os.Exit(m.Run())
	}
	os.Exit(fakeServer())
}

func fakeServer() int {
	fmt.Printf("home=%s marked=%s args=%s %s\n", os.Getenv("ADMIRAL_HOME"), os.Getenv(winservice.SupervisedEnv), strings.Join(os.Args[1:], " "), console())
	runs := os.Getenv(runsFile)
	if runs == "" {
		// Echoing shows the write end is held: a closed or absent stdin would end at once.
		lines := bufio.NewScanner(os.Stdin)
		for lines.Scan() {
			fmt.Println("got " + lines.Text())
		}
		fmt.Println("stdin closed")
		return 0
	}
	before, _ := os.ReadFile(runs)
	if err := os.WriteFile(runs, append(before, '.'), 0o600); err != nil {
		return 1
	}
	if len(before) == 0 {
		fmt.Fprintln(os.Stderr, "crashing")
		return 3
	}
	return 0
}

// installed is a folder holding admiralw.exe and, as admiral.exe, a copy of this test binary.
func installed(t *testing.T) (admiralw, server string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	server = filepath.Join(dir, "admiral.exe")
	// Elsewhere a link, so no write handle to a program about to run is open. Windows won't delete a link to a
	// running program, so it gets a copy.
	if runtime.GOOS == "windows" || os.Link(exe, server) != nil {
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(server, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "admiralw.exe"), server
}

type supervised struct {
	home   string
	sleeps []time.Duration
	host   host
}

func newSupervised(t *testing.T, admiralw string) *supervised {
	t.Helper()
	s := &supervised{home: t.TempDir()}
	t.Setenv("ADMIRAL_HOME", "")
	t.Setenv(runsFile, filepath.Join(t.TempDir(), "runs"))
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.host = host{self: admiralw, now: func() time.Time { return at }, sleep: func(d time.Duration) { s.sleeps = append(s.sleeps, d) }}
	return s
}

func (s *supervised) log(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.home, "logs", "admiral.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheServerIsMarkedItsStdinHeldAndItsOutputKept(t *testing.T) {
	_, server := installed(t)
	t.Setenv(runsFile, "")
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	wait, stdin, err := startServer(server, write)
	_ = write.Close()
	if err != nil {
		t.Fatal(err)
	}
	if stdin == nil {
		t.Fatal("no stdin held")
	}
	lines := bufio.NewScanner(read)
	next := func() string {
		if !lines.Scan() {
			t.Fatal("the server's output ended early")
		}
		return lines.Text()
	}
	if got := next(); !strings.Contains(got, "marked=1 args=--supervised ") || !strings.HasSuffix(got, "console=none") {
		t.Errorf("server started with %q", got)
	}
	if _, err := io.WriteString(stdin, "ping\n"); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != "got ping" {
		t.Errorf("after a line on stdin the server said %q", got)
	}
	_ = stdin.Close()
	if got := next(); got != "stdin closed" {
		t.Errorf("after stdin closed the server said %q", got)
	}
	if code := wait(); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}

func TestACrashedServerIsStartedAgainUntilItExitsCleanly(t *testing.T) {
	admiralw, _ := installed(t)
	s := newSupervised(t, admiralw)
	if code := run([]string{"--home", s.home}, s.host); code != 0 {
		t.Errorf("admiralw exited %d", code)
	}
	if !slices.Equal(s.sleeps, []time.Duration{time.Second}) {
		t.Errorf("waited %v between starts", s.sleeps)
	}
	log := s.log(t)
	for _, want := range []string{"home=" + s.home + " marked=1", "crashing", "2026-01-02T03:04:05Z admiralw: the server exited with code 3; restarting in 1s"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if n := strings.Count(log, "home="); n != 2 {
		t.Errorf("%d runs, want 2:\n%s", n, log)
	}
}

func TestAnElevatedAdmiralwSaysSoAndStartsNothing(t *testing.T) {
	admiralw, _ := installed(t)
	s := newSupervised(t, admiralw)
	s.host.elevated = true
	if err := os.Mkdir(filepath.Join(s.home, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"--home", s.home}, s.host); code != 0 {
		t.Errorf("admiralw exited %d after refusing, want 0", code)
	}
	if log := s.log(t); !strings.Contains(log, "not as administrator") || strings.Contains(log, "home=") {
		t.Errorf("log = %q", log)
	}
}

// Administrator rights must not create, or write through, what the user's account put there.
func TestAnElevatedAdmiralwWritesOnlyIntoARealLogsFolder(t *testing.T) {
	admiralw, _ := installed(t)
	for name, plant := range map[string]func(logs, target string) error{
		"none":   func(string, string) error { return nil },
		"a link": linkFolder,
		"a file": func(logs, _ string) error { return os.WriteFile(logs, nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSupervised(t, admiralw)
			s.host.elevated = true
			logs, target := filepath.Join(s.home, "logs"), t.TempDir()
			if err := plant(logs, target); err != nil {
				t.Fatal(err)
			}
			if code := run([]string{"--home", s.home}, s.host); code != 0 {
				t.Errorf("exit %d, want 0", code)
			}
			if wrote, err := os.ReadDir(target); err != nil || len(wrote) != 0 {
				t.Errorf("wrote through the link: %v %v", wrote, err)
			}
			if _, err := os.Lstat(logs); name == "none" && err == nil {
				t.Error("made the folder")
			}
		})
	}
}

func TestAnElevatedAdmiralwMakesNoDataFolder(t *testing.T) {
	admiralw, _ := installed(t)
	s := newSupervised(t, admiralw)
	s.host.elevated = true
	s.home = filepath.Join(s.home, "data")
	if code := run([]string{"--home", s.home}, s.host); code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	if _, err := os.Lstat(s.home); !os.IsNotExist(err) {
		t.Errorf("the folder is there: %v", err)
	}
}

// linkFolder points logs at target: on Windows with a junction, which needs no right to make.
func linkFolder(logs, target string) error {
	if runtime.GOOS != "windows" {
		return os.Symlink(target, logs)
	}
	return exec.Command("cmd", "/c", "mklink", "/J", logs, target).Run()
}

func TestAdmiralwTriesAnUnusableHomeAgainUntilItCanBeUsed(t *testing.T) {
	admiralw, _ := installed(t)
	s := newSupervised(t, admiralw)
	s.home = filepath.Join(s.home, "data")
	if err := os.WriteFile(s.home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.host.sleep = func(d time.Duration) {
		// In the way for the first two tries.
		if s.sleeps = append(s.sleeps, d); len(s.sleeps) == 2 {
			if err := os.Remove(s.home); err != nil {
				t.Fatal(err)
			}
		}
	}
	if code := run([]string{"--home", s.home}, s.host); code != 0 {
		t.Errorf("admiralw exited %d", code)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(s.sleeps, want) {
		t.Errorf("waited %v, want %v", s.sleeps, want)
	}
	if n := strings.Count(s.log(t), "home="); n != 2 {
		t.Errorf("%d runs, want 2", n)
	}
}

func TestAdmiralwWithNoAdmiralBesideItFails(t *testing.T) {
	s := newSupervised(t, filepath.Join(t.TempDir(), "admiralw.exe"))
	if code := run([]string{"--home", s.home}, s.host); code != 1 {
		t.Errorf("admiralw exited %d, want 1", code)
	}
	if log := s.log(t); !strings.Contains(log, "admiral.exe") {
		t.Errorf("log = %q", log)
	}
}
