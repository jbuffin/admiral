//go:build windows

package codexpane

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/testexe"
)

// Windows has no sh, so the test binary is the wrapper, the fake codex and the server's child.
func TestMain(m *testing.M) {
	switch os.Getenv("CODEXPANE_ROLE") {
	case "wrapper":
		// Everything the wrapper starts is the fake codex.
		_ = os.Setenv("CODEXPANE_ROLE", "fake")
		os.Exit(Run(Options{Socket: os.Getenv("CODEXPANE_SOCKET"), Exe: os.Args[0], Args: os.Args[1:], Wait: 20 * time.Second}))
	case "fake":
		os.Exit(fakeCodex())
	case "sleeper":
		// Takes the break and stays, so only a kill ends it.
		broke := make(chan os.Signal, 1)
		signal.Notify(broke, os.Interrupt)
		fmt.Println("ready")
		for range broke {
		}
	}
	if err := testexe.OwnNewFiles(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func record(name, body string) {
	dir := os.Getenv("FAKE_DIR")
	_ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)
}

// fakeCodex is the server or the TUI; the TUI exits at once with 7.
func fakeCodex() int {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--help" {
		return 0
	}
	if len(args) == 0 || args[0] != "app-server" {
		record("tui.argv", strings.Join(args, "\n"))
		return 7
	}
	// Before the socket listens, so a break sent by the wrapper always finds the handler.
	broke := make(chan os.Signal, 1)
	signal.Notify(broke, os.Interrupt)
	path := strings.TrimPrefix(args[slices.Index(args, "--listen")+1], "unix://")
	cx := filepath.Dir(path)
	record("found", fmt.Sprintf("admiral=%v cx=%v", exists(filepath.Dir(cx)), exists(cx)))
	record("server.argv", strings.Join(args, "\n"))
	// Codex makes its own folder.
	_ = os.Mkdir(cx, 0o700)
	held := exec.Command(os.Args[0])
	held.Env = append(os.Environ(), "CODEXPANE_ROLE=sleeper")
	up, err := held.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := held.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	record("child.pid", strconv.Itoa(held.Process.Pid))
	if _, err := bufio.NewReader(up).ReadString('\n'); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	<-broke
	record("server.broke", "")
	return 0
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

type paneRun struct {
	dir, socket, stderr string
	code                int
}

func (r paneRun) read(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	return string(b), err == nil
}

// shortTemp keeps a socket path under it within 108 bytes, which t.TempDir does not.
func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// runPane launches one ship's pane the way the launcher does, with localAppData as %LOCALAPPDATA%.
func runPane(t *testing.T, localAppData string) paneRun {
	t.Helper()
	t.Setenv("LOCALAPPDATA", localAppData)
	socket, err := SocketPath(os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	r := paneRun{dir: shortTemp(t), socket: socket}
	cmd := exec.Command(os.Args[0], "-m", "gpt-test")
	cmd.Env = append(os.Environ(), "CODEXPANE_ROLE=wrapper", "CODEXPANE_SOCKET="+socket, "FAKE_DIR="+r.dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	_ = cmd.Run()
	r.stderr, r.code = stderr.String(), cmd.ProcessState.ExitCode()
	return r
}

func TestWindowsShipRunsBehindAServerInTheCxFolder(t *testing.T) {
	local := shortTemp(t)
	cx := filepath.Join(local, "admiral", "cx")
	r := runPane(t, local)
	if filepath.Dir(r.socket) != cx {
		t.Errorf("socket = %q, want it in %q", r.socket, cx)
	}
	if got := DaemonDir(); got != cx {
		t.Errorf("DaemonDir = %q, want %q: the listen path is the socket's real path", got, cx)
	}
	if got, _ := r.read("found"); got != "admiral=true cx=false" {
		t.Fatalf("the server found %q, want Admiral's folder made and cx left to Codex; stderr: %s", got, r.stderr)
	}
	tui, _ := r.read("tui.argv")
	if r.code != 7 || !strings.HasPrefix(tui, "--remote\nunix://"+r.socket+"\n") {
		t.Errorf("exit %d, TUI argv %q; want the TUI's 7, run with --remote", r.code, tui)
	}
	if exists(r.socket) {
		t.Error("the socket file is still there")
	}
}

func TestWindowsStopBreaksTheServerAndEndsItsChildren(t *testing.T) {
	r := runPane(t, shortTemp(t))
	if _, ok := r.read("server.broke"); !ok {
		t.Fatalf("the server was not asked to stop with a console break; stderr: %s", r.stderr)
	}
	s, _ := r.read("child.pid")
	pid, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	if event, err := windows.WaitForSingleObject(h, 10_000); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Errorf("the server's child (pid %d) is still running", pid)
	}
}

func TestWindowsAdmiralNeverRewritesTheCxFoldersSecurity(t *testing.T) {
	local := shortTemp(t)
	cx := filepath.Join(local, "admiral", "cx")
	if err := os.MkdirAll(cx, 0o700); err != nil {
		t.Fatal(err)
	}
	security := func() string {
		sd, err := windows.GetNamedSecurityInfo(cx, windows.SE_FILE_OBJECT,
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	before := security()
	r := runPane(t, local)
	if _, ok := r.read("server.argv"); !ok {
		t.Errorf("no server was started with a cx folder already there; stderr: %s", r.stderr)
	}
	if after := security(); after != before {
		t.Errorf("cx security changed from %s to %s", before, after)
	}
}

func TestWindowsSocketPathOver108BytesRunsPlainCodexAndNamesTheLength(t *testing.T) {
	local := filepath.Join(shortTemp(t), strings.Repeat("a", 90))
	if err := os.MkdirAll(local, 0o700); err != nil {
		t.Fatal(err)
	}
	r := runPane(t, local)
	if _, ok := r.read("server.argv"); ok {
		t.Error("a server was started for a path that cannot be bound")
	}
	if tui, _ := r.read("tui.argv"); tui != "-m\ngpt-test" || r.code != 7 {
		t.Errorf("exit %d, TUI argv %q; want the plain TUI", r.code, tui)
	}
	if len(r.socket) <= 108 || !strings.Contains(r.stderr, strconv.Itoa(len(r.socket))) {
		t.Errorf("stderr = %q, want the reason to name the path's %d bytes", r.stderr, len(r.socket))
	}
}
