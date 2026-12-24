//go:build !windows

package codexpane

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/testexe"
)

// The test binary plays three parts, chosen by CODEXPANE_ROLE: the wrapper under test, a fake
// codex (the shim script below sets the role) and a sleeper the fake server leaves behind.
func TestMain(m *testing.M) {
	switch os.Getenv("CODEXPANE_ROLE") {
	case "wrapper":
		ms, _ := strconv.Atoi(os.Getenv("CODEXPANE_WAIT_MS"))
		os.Exit(Run(Options{Socket: os.Getenv("CODEXPANE_SOCKET"), Exe: os.Getenv("CODEXPANE_EXE"),
			Args: os.Args[1:], Wait: time.Duration(ms) * time.Millisecond}))
	case "fake":
		os.Exit(runFake())
	case "sleeper":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func writeFile(dir, name, body string) {
	_ = os.WriteFile(filepath.Join(dir, name+".part"), []byte(body), 0o600)
	_ = os.Rename(filepath.Join(dir, name+".part"), filepath.Join(dir, name))
}

func nul(args []string) string {
	var b strings.Builder
	for _, a := range args {
		b.WriteString(a + "\x00")
	}
	return b.String()
}

// runFake is codex: `app-server --listen unix://PATH …` is the server, anything else the TUI.
// FAKE_SERVER is serve (default), never (never listens) or exit-early; FAKE_TUI is exit:<n>, hold
// (until the file tui-release exists) or echo-stdin.
func runFake() int {
	dir := os.Getenv("FAKE_DIR")
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--help" {
		fmt.Println("Usage: codex [OPTIONS]")
		if os.Getenv("FAKE_NO_DAEMON") == "1" {
			fmt.Println("      --no-daemon  Do not use the shared daemon")
		}
		return 0
	}
	if len(args) > 0 && args[0] == "--no-daemon" && os.Getenv("FAKE_NO_DAEMON") != "1" {
		fmt.Fprintln(os.Stderr, "error: unexpected argument '--no-daemon' found")
		return 2
	}
	if len(args) > 0 && args[0] == "app-server" {
		return fakeServer(dir, args)
	}
	return fakeTUI(dir, args)
}

func fakeServer(dir string, args []string) int {
	writeFile(dir, "server.argv", nul(args))
	writeFile(dir, "server.env", strings.Join(os.Environ(), "\n"))
	writeFile(dir, "server.pid", strconv.Itoa(os.Getpid()))
	mode := os.Getenv("FAKE_SERVER")
	if mode == "refuse" || mode == "refuse-leaving-a-child" {
		for i := range 2000 {
			fmt.Fprintf(os.Stderr, "startup detail %04d: nothing of interest to anyone\n", i)
		}
		fmt.Fprintln(os.Stderr, refusal)
		if mode == "refuse-leaving-a-child" {
			held := exec.Command(os.Args[0])
			held.Env = append(os.Environ(), "CODEXPANE_ROLE=sleeper")
			held.Stdout, held.Stderr = os.Stdout, os.Stderr
			if err := held.Start(); err == nil {
				writeFile(dir, "server.child.pid", strconv.Itoa(held.Process.Pid))
			}
		}
		return 1
	}
	if mode == "exit-early" {
		fmt.Fprintln(os.Stderr, "error: unrecognized subcommand 'app-server'")
		return 2
	}
	fmt.Println("SERVER-NOISE")
	fmt.Fprintln(os.Stderr, "SERVER-NOISE")
	sleeper := exec.Command(os.Args[0])
	sleeper.Env = append(os.Environ(), "CODEXPANE_ROLE=sleeper")
	if err := sleeper.Start(); err == nil {
		writeFile(dir, "server.child.pid", strconv.Itoa(sleeper.Process.Pid))
	}
	// A hook as the server would run it: a child that reads the pane's variables.
	_ = exec.Command("/bin/sh", "-c", `printf '%s %s' "$ADMIRAL_PANE" "$ADMIRAL_SHIP" > "$FAKE_DIR/hook.out"`).Run()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		writeFile(dir, "server.stdin-eof", "")
	}()
	if mode == "never" {
		time.Sleep(time.Minute)
		return 0
	}
	var path string
	for i, a := range args {
		if a == "--listen" && i+1 < len(args) {
			path = strings.TrimPrefix(args[i+1], "unix://")
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false) // a killed codex leaves its socket too
	writeFile(dir, "server.listening", "")
	for {
		c, err := l.Accept()
		if err != nil {
			return 1
		}
		_ = c.Close()
	}
}

func fakeTUI(dir string, args []string) int {
	writeFile(dir, "tui.argv", nul(args))
	writeFile(dir, "tui.env", strings.Join(os.Environ(), "\n"))
	writeFile(dir, "tui.pid", strconv.Itoa(os.Getpid()))
	if i := slices.Index(args, "--remote"); i >= 0 && i+1 < len(args) {
		if c, err := net.Dial("unix", strings.TrimPrefix(args[i+1], "unix://")); err == nil {
			_ = c.Close()
			writeFile(dir, "tui.connected", "")
		}
	}
	mode := os.Getenv("FAKE_TUI")
	if mode == "hold" {
		// Before tui.started, so a signal sent once the test sees the marker never finds the default action.
		signal.Notify(make(chan os.Signal, 8), syscall.SIGINT, syscall.SIGQUIT)
	}
	writeFile(dir, "tui.started", "")
	switch {
	case strings.HasPrefix(mode, "exit:"):
		n, _ := strconv.Atoi(strings.TrimPrefix(mode, "exit:"))
		return n
	case mode == "hold":
		// A real TUI handles Ctrl-C itself (raw mode); the fake just survives it.
		waitForFile(filepath.Join(dir, "tui-release"), 30*time.Second)
	case mode == "echo-stdin":
		waitForFile(filepath.Join(dir, "server.stdin-eof"), 5*time.Second)
		fmt.Println("TUI-OUT")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		writeFile(dir, "tui.stdin", strings.TrimSpace(line))
	}
	return 0
}

func waitForFile(path string, d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

var hookFlags = []string{
	"-c", `hooks.Stop=[{hooks=[{type="command",command="admiral hook Stop"}]}]`,
	"-c", `hooks.SessionStart=[{hooks=[{type="command",command="admiral hook SessionStart"}]}]`,
}

// shipArgs is what the launcher puts after the exe: the dock's and the model's flags,
// Admiral's hook flags and bell, then the prompt.
var shipArgs = append(append([]string{"-m", "gpt-test", "-c", `model_reasoning_effort="high"`}, hookFlags...),
	"-c", `tui.notification_method="bel"`, "--", "do it")

type setup struct {
	noSocket    bool // the launcher could name no socket
	server, tui string
	wait        time.Duration
	socketDir   string // a name under the temp dir; "d" when empty
	stdin       bool   // give the wrapper a pipe for stdin, held open
	noDaemon    bool   // the fake codex lists --no-daemon in --help, as 0.167.1 does
	args        []string
}

type rig struct {
	t         *testing.T
	dir       string // what the fakes record into
	socket    string
	cmd       *exec.Cmd
	tree      *childproc.Tree
	stdin     io.WriteCloser
	out, errb *syncBuf
	done      chan int
}

func shortTemp(t *testing.T) string {
	t.Helper()
	// A unix socket path is limited to 104 bytes on macOS.
	tmp, err := os.MkdirTemp("", "cp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	return tmp
}

func start(t *testing.T, s setup) *rig {
	t.Helper()
	tmp := shortTemp(t)
	r := &rig{t: t, dir: filepath.Join(tmp, "fake"), out: &syncBuf{}, errb: &syncBuf{}, done: make(chan int, 1)}
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := s.socketDir
	if name == "" {
		name = "d"
	}
	r.socket = filepath.Join(tmp, name, "s.sock")
	if s.noSocket {
		r.socket = ""
	}
	shim := filepath.Join(tmp, "codex")
	testexe.Write(t, shim, "#!/bin/sh\nCODEXPANE_ROLE=fake exec '"+os.Args[0]+"' \"$@\"\n")
	// A codex on PATH is one the wrapper must never run: the dock's exe is given by path.
	decoy := filepath.Join(tmp, "path")
	if err := os.Mkdir(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(decoy, "codex"), "#!/bin/sh\n: > '"+filepath.Join(r.dir, "decoy-ran")+"'\n")
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CODEXPANE_") && !strings.HasPrefix(kv, "FAKE_") && !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	wait := s.wait
	if wait == 0 {
		wait = 5 * time.Second
	}
	env = append(env, "PATH="+decoy+":"+os.Getenv("PATH"), "ADMIRAL_PANE=%7", "ADMIRAL_SHIP=dory",
		"CODEXPANE_ROLE=wrapper", "CODEXPANE_SOCKET="+r.socket, "CODEXPANE_EXE="+shim,
		"CODEXPANE_WAIT_MS="+strconv.Itoa(int(wait.Milliseconds())),
		"FAKE_DIR="+r.dir, "FAKE_SERVER="+s.server, "FAKE_TUI="+s.tui)
	if s.noDaemon {
		env = append(env, "FAKE_NO_DAEMON=1")
	}
	args := s.args
	if args == nil {
		args = shipArgs
	}
	r.cmd = exec.Command(os.Args[0], args...)
	r.cmd.Env = env
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.errb
	tree := childproc.New(r.cmd)
	r.cmd.WaitDelay = 3 * time.Second
	if s.stdin {
		var err error
		if r.stdin, err = r.cmd.StdinPipe(); err != nil {
			t.Fatal(err)
		}
	}
	if err := tree.Start(); err != nil {
		t.Fatal(err)
	}
	r.tree = tree
	t.Cleanup(func() {
		_ = tree.Kill()
		_ = tree.Close()
		for _, f := range []string{"server.pid", "server.child.pid", "tui.pid"} {
			if pid := r.pid(f); pid > 0 {
				_ = childproc.KillPID(pid)
			}
		}
	})
	go func() {
		err := r.cmd.Wait()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			code = -2
		}
		r.done <- code
	}()
	return r
}

func (r *rig) read(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	return string(b), err == nil
}

func (r *rig) waitFile(name string) string {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s, ok := r.read(name); ok {
			return s
		}
	}
	r.t.Fatalf("%s never appeared; wrapper stderr: %q", name, r.errb.String())
	return ""
}

func (r *rig) pid(name string) int {
	s, _ := r.read(name)
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func (r *rig) argv(name string) []string {
	s, ok := r.read(name)
	if !ok {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

func (r *rig) exit() int {
	r.t.Helper()
	select {
	case code := <-r.done:
		r.done <- code
		return code
	case <-time.After(8 * time.Second):
		r.t.Fatal("the wrapper never exited")
		return 0
	}
}

func (r *rig) exited() bool {
	select {
	case code := <-r.done:
		r.done <- code
		return true
	default:
		return false
	}
}

func alive(pid int) bool {
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	s := strings.TrimSpace(string(out))
	return s != "" && !strings.HasPrefix(s, "Z")
}

func (r *rig) expectGone(what string, pid int) {
	r.t.Helper()
	if pid <= 0 {
		r.t.Fatalf("no pid recorded for %s", what)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !alive(pid) {
			return
		}
	}
	r.t.Errorf("%s (pid %d) is still running", what, pid)
}

func (r *rig) expectNoSocket() {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Lstat(r.socket); os.IsNotExist(err) {
			return
		}
	}
	r.t.Errorf("the socket %s is still there", r.socket)
}

// expectNothingLeft is the contract after any end: no server, none of its children, no socket.
func (r *rig) expectNothingLeft() {
	r.t.Helper()
	r.expectGone("the server", r.pid("server.pid"))
	r.expectGone("the server's child", r.pid("server.child.pid"))
	r.expectNoSocket()
}

func TestTUIRunsRemoteBehindTheServerThatCameUp(t *testing.T) {
	r := start(t, setup{tui: "exit:0"})
	r.exit()
	wantTUI := append([]string{"--remote", "unix://" + r.socket}, shipArgs...)
	if got := r.argv("tui.argv"); !reflect.DeepEqual(got, wantTUI) {
		t.Errorf("the TUI ran with %q, want --remote right after the exe, then the ship's args:\n%q", got, wantTUI)
	}
	if _, ok := r.read("tui.connected"); !ok {
		t.Error("the TUI started before the server accepted connections")
	}
	if _, ok := r.read("decoy-ran"); ok {
		t.Error("the wrapper ran codex from PATH, not the exe it was given")
	}
}

var resumeArgs = []string{"resume", "01a1cc45-4c41-7913-b762-947f749d8821"}

func TestAResumedThreadStaysAheadOfRemote(t *testing.T) {
	r := start(t, setup{tui: "exit:0", args: slices.Concat(resumeArgs, shipArgs)})
	r.exit()
	want := slices.Concat(resumeArgs, []string{"--remote", "unix://" + r.socket}, shipArgs)
	if got := r.argv("tui.argv"); !reflect.DeepEqual(got, want) {
		t.Errorf("the TUI ran with %q, want %q", got, want)
	}
	if got := r.argv("server.argv"); slices.Contains(got, resumeArgs[0]) || slices.Contains(got, resumeArgs[1]) {
		t.Errorf("the server ran with %q, want it given no thread to resume", got)
	}
}

func TestAResumedThreadStaysAheadOfNoDaemonOnFallback(t *testing.T) {
	r := start(t, setup{server: "exit-early", tui: "exit:0", noDaemon: true, args: slices.Concat(resumeArgs, shipArgs)})
	r.exit()
	want := slices.Concat(resumeArgs, []string{"--no-daemon"}, shipArgs)
	if got := r.argv("tui.argv"); !reflect.DeepEqual(got, want) {
		t.Errorf("the fallback ran with %q, want %q", got, want)
	}
}

func TestAResumeThatNamesNoThreadDoesNotMoveRemote(t *testing.T) {
	args := []string{"resume", "-c", "k=v"}
	r := start(t, setup{tui: "exit:0", args: args})
	r.exit()
	want := slices.Concat([]string{"--remote", "unix://" + r.socket}, args)
	if got := r.argv("tui.argv"); !reflect.DeepEqual(got, want) {
		t.Errorf("the TUI ran with %q, want %q", got, want)
	}
}

func TestServerGetsTheConfigFlagsAndNothingElse(t *testing.T) {
	r := start(t, setup{tui: "exit:0"})
	r.exit()
	// -m and the prompt stay on the TUI; tools and the model run in the server, so it gets every
	// -c except the TUI's own.
	want := append([]string{"app-server", "--listen", "unix://" + r.socket, "-c", `model_reasoning_effort="high"`}, hookFlags...)
	if got := r.argv("server.argv"); !reflect.DeepEqual(got, want) {
		t.Errorf("the server ran with %q, want %q", got, want)
	}
}

func TestServerFlagsPicksConfigAndFeatureFlagsBeforeDashDash(t *testing.T) {
	got := serverFlags([]string{"-m", "x", "-c", "a=1", "--config=b=2", "-cc=3", "-c=d=4", "--enable", "f", "--disable=g",
		"-c", "tui.x=1", "--sandbox", "read-only", "--", "-c", "hooks.x=1"})
	want := []string{"-c", "a=1", "--config", "b=2", "-c", "c=3", "-c", "d=4", "--enable", "f", "--disable", "g"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("serverFlags = %q, want %q", got, want)
	}
}

func TestTUIExitStopsTheServerAndPassesItsStatus(t *testing.T) {
	r := start(t, setup{tui: "exit:7"})
	if code := r.exit(); code != 7 {
		t.Errorf("the wrapper exited %d, want the TUI's 7", code)
	}
	r.expectNothingLeft()
}

func TestServerThatNeverComesUpFallsBackToPlainCodex(t *testing.T) {
	r := start(t, setup{server: "never", tui: "exit:3", wait: 400 * time.Millisecond})
	if code := r.exit(); code != 3 {
		t.Errorf("the wrapper exited %d, want the plain run's 3", code)
	}
	expectPlain(t, r, false)
	r.expectNothingLeft()
	if !strings.Contains(r.errb.String(), "did not listen") {
		t.Errorf("stderr = %q, want a line saying why the ship fell back", r.errb.String())
	}
}

func TestFallbackKeepsTheHookEnvironmentOnACodexThatHasNoDaemonFlag(t *testing.T) {
	r := start(t, setup{server: "never", tui: "exit:3", wait: 300 * time.Millisecond, noDaemon: true})
	if code := r.exit(); code != 3 {
		t.Errorf("the wrapper exited %d, want the plain run's 3", code)
	}
	expectPlain(t, r, true)
}

func TestServerThatExitsEarlyFallsBackAtOnce(t *testing.T) {
	started := time.Now()
	r := start(t, setup{server: "exit-early", tui: "exit:4", wait: 20 * time.Second})
	if code := r.exit(); code != 4 {
		t.Errorf("the wrapper exited %d, want the plain run's 4", code)
	}
	if took := time.Since(started); took > 6*time.Second {
		t.Errorf("fell back after %v: it waited out the timeout on a server that had already exited", took)
	}
	expectPlain(t, r, false)
	if !strings.Contains(r.errb.String(), "exited before it listened") {
		t.Errorf("stderr = %q, want a line saying why the ship fell back", r.errb.String())
	}
	r.expectNoSocket()
}

const refusal = "Error: socket directory is not private to the current user"

func TestTheReasonForAFallbackCarriesWhatTheServerSaid(t *testing.T) {
	for name, server := range map[string]string{
		"it exits":                             "refuse",
		"it leaves a child holding its output": "refuse-leaving-a-child",
	} {
		t.Run(name, func(t *testing.T) {
			r := start(t, setup{server: server, tui: "exit:4", wait: 20 * time.Second})
			if code := r.exit(); code != 4 {
				t.Errorf("the wrapper exited %d, want the plain run's 4", code)
			}
			expectPlain(t, r, false)
			got := r.errb.String()
			if !strings.Contains(got, refusal) {
				t.Errorf("stderr = %.300q, want the server's own %q in the reason", got, refusal)
			}
			if strings.Contains(got, "startup detail 0000") || len(got) > 16<<10 {
				t.Errorf("stderr is %d bytes, want only the last lines of what the server said", len(got))
			}
		})
	}
}

func TestALaunchWithNoSocketRunsPlainCodexAndNamesLocalAppData(t *testing.T) {
	r := start(t, setup{noSocket: true, tui: "exit:4"})
	if code := r.exit(); code != 4 {
		t.Errorf("the wrapper exited %d, want the plain run's 4", code)
	}
	expectPlain(t, r, false)
	if got := r.errb.String(); !strings.Contains(got, "LOCALAPPDATA") {
		t.Errorf("stderr = %q, want the reason to name LOCALAPPDATA", got)
	}
	if argv := r.argv("server.argv"); argv != nil {
		t.Errorf("an app-server ran with %q, want none", argv)
	}
}

// expectPlain: the exe ran with the ship's args and no --remote, and with --no-daemon first
// only when the exe advertises it (an older Codex rejects it).
func expectPlain(t *testing.T, r *rig, noDaemon bool) {
	t.Helper()
	got := r.argv("tui.argv")
	want := shipArgs
	if noDaemon {
		want = append([]string{"--no-daemon"}, shipArgs...)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the fallback ran with %q, want %q", got, want)
	}
}

func TestPaneKilledOrTerminatedStopsTheServer(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			r := start(t, setup{tui: "hold"})
			r.waitFile("tui.started")
			if err := r.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			r.expectNothingLeft()
		})
	}
}

func TestCtrlCAndQuitDoNotEndTheShip(t *testing.T) {
	r := start(t, setup{tui: "hold"})
	r.waitFile("tui.started")
	// A real Ctrl-C goes to the pane's foreground group; the server, in its own, is out of reach.
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT} {
		if err := r.tree.Signal(sig); err != nil {
			t.Fatal(err)
		}
	}
	holds := func() bool {
		if r.exited() {
			return false
		}
		for _, f := range []string{"server.pid", "server.child.pid", "tui.pid"} {
			if !alive(r.pid(f)) {
				return false
			}
		}
		_, err := os.Lstat(r.socket)
		return err == nil
	}
	for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !holds() {
			t.Fatal("the ship or the server ended on SIGINT or SIGQUIT")
		}
	}
	writeFile(r.dir, "tui-release", "")
	if code := r.exit(); code != 0 {
		t.Errorf("the wrapper exited %d, want the TUI's 0", code)
	}
	r.expectNothingLeft()
}

func TestSignalWhileWaitingForTheServerCleansUpAndExits(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			r := start(t, setup{server: "never", tui: "exit:0", wait: 20 * time.Second})
			r.waitFile("server.child.pid")
			if err := r.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if code := r.exit(); code != 128+int(sig) {
				t.Errorf("the wrapper exited %d, want %d", code, 128+int(sig))
			}
			if _, ok := r.read("tui.started"); ok {
				t.Error("the TUI ran after the wrapper was told to end")
			}
			r.expectNothingLeft()
		})
	}
}

// A server reaped before stop began may have left its pid to someone else's group.
func TestStopSignalsNoGroupOfAServerAlreadyReaped(t *testing.T) {
	bystander := exec.Command("sleep", "30")
	tree := childproc.New(bystander)
	if err := tree.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bystander.Process.Kill(); _ = bystander.Wait(); _ = tree.Close() })
	exited := make(chan struct{})
	close(exited)
	s := &server{tree: tree, exited: exited}
	s.stop(Options{Socket: filepath.Join(shortTemp(t), "s.sock")})
	time.Sleep(100 * time.Millisecond)
	if !alive(bystander.Process.Pid) {
		t.Error("stop killed a process group of a server that had already exited")
	}
}

func TestServerStaysOffTheTerminal(t *testing.T) {
	r := start(t, setup{tui: "echo-stdin", stdin: true})
	r.waitFile("tui.started")
	if _, err := io.WriteString(r.stdin, "typed\n"); err != nil {
		t.Fatal(err)
	}
	r.exit()
	if _, ok := r.read("server.stdin-eof"); !ok || r.pid("server.pid") == 0 {
		t.Fatal("the server's stdin did not end at once while the wrapper's stayed open")
	}
	if got, _ := r.read("tui.stdin"); got != "typed" {
		t.Errorf("the TUI read %q from the terminal, want the typed line", got)
	}
	if !strings.Contains(r.out.String(), "TUI-OUT") {
		t.Errorf("stdout = %q, want the TUI's output passed through", r.out.String())
	}
	for name, got := range map[string]string{"stdout": r.out.String(), "stderr": r.errb.String()} {
		if strings.Contains(got, "SERVER-NOISE") {
			t.Errorf("the server's output reached the terminal's %s: %q", name, got)
		}
	}
}

func TestServerSeesThePanesEnvironmentForItsHooks(t *testing.T) {
	r := start(t, setup{tui: "exit:0"})
	r.exit()
	if got, _ := r.read("hook.out"); got != "%7 dory" {
		t.Errorf("a hook run by the server saw ADMIRAL_PANE and ADMIRAL_SHIP as %q, want %q", got, "%7 dory")
	}
}

func TestUnsafeSocketDirFallsBackToPlainCodex(t *testing.T) {
	tmp := shortTemp(t)
	real := filepath.Join(tmp, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(tmp, "link")); err != nil {
		t.Fatal(err)
	}
	// start makes its own temp dir, so aim the socket at the planted link through a relative name.
	r := start(t, setup{tui: "exit:5", socketDir: "../" + filepath.Base(tmp) + "/link"})
	if code := r.exit(); code != 5 {
		t.Errorf("the wrapper exited %d, want the plain run's 5", code)
	}
	expectPlain(t, r, false)
	if !strings.Contains(r.errb.String(), "not a plain directory") {
		t.Errorf("stderr = %q, want a line saying why the ship fell back", r.errb.String())
	}
	if _, ok := r.read("server.argv"); ok {
		t.Error("a server was started with its socket in a linked directory")
	}
	if entries, _ := os.ReadDir(real); len(entries) != 0 {
		t.Errorf("something was created behind the link: %v", entries)
	}
}

func TestSocketDirIsPrivateAndOurs(t *testing.T) {
	parent := shortTemp(t)

	t.Run("a missing one is created with mode 0700", func(t *testing.T) {
		dir := filepath.Join(parent, "new")
		if err := EnsureSocketDir(dir); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("Lstat = %v, %v; want a directory with mode 0700", fi, err)
		}
	})
	t.Run("one of ours with mode 0700 is used", func(t *testing.T) {
		dir := filepath.Join(parent, "ok")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := EnsureSocketDir(dir); err != nil {
			t.Errorf("EnsureSocketDir = %v, want it accepted", err)
		}
	})
	t.Run("a symlink is refused, even to a safe directory", func(t *testing.T) {
		real := filepath.Join(parent, "real")
		if err := os.Mkdir(real, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(parent, "link")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		if err := EnsureSocketDir(link); err == nil {
			t.Error("EnsureSocketDir accepted a symlink")
		}
	})
	t.Run("another owner is refused", func(t *testing.T) {
		dir := filepath.Join(parent, "theirs")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		was := ownedByUser
		t.Cleanup(func() { ownedByUser = was })
		ownedByUser = func(string) bool { return false }
		if err := EnsureSocketDir(dir); err == nil || !strings.Contains(err.Error(), "not owned") {
			t.Errorf("EnsureSocketDir = %v, want a directory owned by someone else refused", err)
		}
	})
	t.Run("a wider mode is refused", func(t *testing.T) {
		dir := filepath.Join(parent, "wide")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := testexe.ChmodDir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := EnsureSocketDir(dir); err == nil {
			t.Error("EnsureSocketDir accepted a directory with mode 0755")
		}
	})
}

func TestSocketPathIsPerLaunchAndShortEnoughForAnyUID(t *testing.T) {
	const maxUID = 4294967294
	seen := map[string]bool{}
	for range 20 {
		p, err := SocketPath(maxUID)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(p); n >= 104 {
			t.Fatalf("%q is %d bytes, over macOS's 104-byte limit once NUL-terminated", p, n)
		}
		if !strings.HasPrefix(p, "/tmp/admiral-4294967294/") || !strings.HasSuffix(p, ".sock") {
			t.Fatalf("path = %q, want /tmp/admiral-<uid>/<hash>.sock", p)
		}
		seen[p] = true
	}
	if len(seen) != 20 {
		t.Errorf("20 launches got %d distinct paths", len(seen))
	}
}

// Codex 0.167.1 makes the listen path a symlink to a socket in its daemon directory, next to a
// .lock file; on macOS the directory is reached through /tmp, itself a symlink.
func TestUncleanServerExitLeavesNeitherTheLinkNorItsTarget(t *testing.T) {
	base := shortTemp(t)
	realRoot := filepath.Join(base, "real")
	if err := os.Mkdir(realRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realRoot, filepath.Join(base, "prefix")); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "prefix", "daemon")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	realDaemon := filepath.Join(realRoot, "daemon")
	daemonDir = func(int) string { return root }
	t.Cleanup(func() { daemonDir = func(uid int) string { return fmt.Sprintf("/tmp/codex-daemon-%d", uid) } })
	other := filepath.Join(shortTemp(t), "x.sock")
	nested := filepath.Join(realDaemon, "sub")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, target string // target as the link's value
		lock, gone   bool
	}{
		{"through the symlinked prefix", filepath.Join(realDaemon, "h1"), true, true},
		{"through the daemon path as given", filepath.Join(root, "h2"), true, true},
		{"elsewhere", other, false, false},
		{"a subdirectory of the daemon directory", filepath.Join(nested, "h3"), false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, err := net.Listen("unix", c.target)
			if err != nil {
				t.Fatal(err)
			}
			l.(*net.UnixListener).SetUnlinkOnClose(false)
			defer l.Close()
			lock := c.target + ".lock"
			if err := os.WriteFile(lock, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(shortTemp(t), "s.sock")
			if err := os.Symlink(c.target, link); err != nil {
				t.Fatal(err)
			}
			removeSocket(Options{Socket: link})
			if _, err := os.Lstat(link); err == nil {
				t.Error("the link is still there")
			}
			for _, f := range []string{c.target, lock} {
				_, err := os.Lstat(f)
				if gone := err != nil; gone != c.gone {
					t.Errorf("%s gone = %v, want %v", filepath.Base(f), gone, c.gone)
				}
			}
		})
	}
}

func TestDaemonDirThatIsOpenToOthersIsLeftAlone(t *testing.T) {
	root := shortTemp(t)
	if err := testexe.ChmodDir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	daemonDir = func(int) string { return root }
	t.Cleanup(func() { daemonDir = func(uid int) string { return fmt.Sprintf("/tmp/codex-daemon-%d", uid) } })
	target := filepath.Join(root, "h")
	l, err := net.Listen("unix", target)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	defer l.Close()
	link := filepath.Join(shortTemp(t), "s.sock")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	removeSocket(Options{Socket: link})
	if _, err := os.Lstat(target); err != nil {
		t.Error("removed a socket from a daemon directory that group and others can write")
	}
}

func TestTheDaemonDirIsUnderSlashTmpWhateverTMPDIRSays(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	want := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	if got := DaemonDir(); got != want {
		t.Errorf("DaemonDir = %q, want %q: Codex derives it from /tmp and the uid alone", got, want)
	}
}
