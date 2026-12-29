//go:build unix

package tmuxtest

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func needTmux(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	return tmux
}

// startServer starts a server on sock the way Admiral's host does, and returns its pid.
func startServer(t *testing.T, tmux, sock string) int {
	t.Helper()
	cmd := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", "_admiral", "tail", "-f", "/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start tmux: %v\n%s", err, out)
	}
	pid, ok := serverPid(tmux, sock)
	if !ok {
		t.Fatal("the server started but does not answer")
	}
	return pid
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestNoServerUnderDirOutlivesTheTest(t *testing.T) {
	tmux := needTmux(t)
	var station, fleet int
	var dir string
	t.Run("a test that starts servers", func(t *testing.T) {
		dir = Dir(t, "tt")
		if err := os.MkdirAll(filepath.Join(dir, "tmux"), 0o700); err != nil {
			t.Fatal(err)
		}
		station = startServer(t, tmux, filepath.Join(dir, "tmux.sock"))
		fleet = startServer(t, tmux, filepath.Join(dir, "tmux", "work.sock"))
	})
	for name, pid := range map[string]int{"station": station, "fleet": fleet} {
		if alive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("the %s server (pid %d) outlived the test that started it", name, pid)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s is still there after the test: %v", dir, err)
	}
}

func TestReapKillsAndReportsAServerWhoseSocketIsGone(t *testing.T) {
	tmux := needTmux(t)
	dir, err := os.MkdirTemp("/tmp", "tt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "tmux.sock")
	pid := startServer(t, tmux, sock)
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	// kill-server can no longer reach it: only its command line still names the socket.
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	// The server never exits by itself, so Reap waits out the whole bound before it kills it.
	bound := exitBound
	exitBound = 200 * time.Millisecond
	leaked := Reap(dir)
	exitBound = bound
	if len(leaked) != 1 || !strings.Contains(leaked[0], "pid "+strconv.Itoa(pid)) {
		t.Errorf("Reap = %q, want the server on the removed socket (pid %d)", leaked, pid)
	}
	if !waitExit(pid, exitBound) {
		t.Errorf("the server on the removed socket (pid %d) is still running after Reap", pid)
	}
}

// A client killed while it starts a server leaves the server detached with its socket still to be bound.
func TestReapKillsAServerThatHadNotBoundItsSocket(t *testing.T) {
	tmux := needTmux(t)
	dir, err := os.MkdirTemp("/tmp", "tt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	gate := filepath.Join(dir, "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	open, err := os.OpenFile(gate, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = open.Close() }()
	// The inner shell stands in for the fork tmux daemonizes from: it has no parent, names the socket, and exits once it
	// has left the server behind, still to bind.
	out, err := exec.Command("/bin/sh", "-c", `/bin/sh -c 'read -r _ < "$1" && shift && { "$@" </dev/null >/dev/null 2>&1 & }' starting "$@" >/dev/null 2>&1 & echo $!`,
		"sh", gate, tmux, "-f", "/dev/null", "-D", "-S", filepath.Join(dir, "tmux.sock")).Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	reapScanned = sync.OnceFunc(func() { _, _ = open.WriteString("\n") })
	defer func() { reapScanned = func() {} }()

	if leaked := Reap(dir); len(leaked) != 0 {
		t.Errorf("Reap = %q, want the server ended by kill-server", leaked)
	}
	if left := Survivors(dir); len(left) != 0 {
		t.Errorf("still running after Reap: %v", left)
	}
}

// leashChild is set in the environment of the test binary run as the test process that dies.
const leashChild = "TMUXTEST_LEASH_CHILD"

// TestLeashChild is the test process that dies: it starts a server and a held process, prints their pids and its
// directory, and kills itself so no cleanup runs, as go test's -timeout or a ^C would.
func TestLeashChild(t *testing.T) {
	if os.Getenv(leashChild) == "" {
		t.Skip("run by TestTheLeashKillsServersWhenTheTestProcessDies")
	}
	tmux := needTmux(t)
	dir := Dir(t, "tt")
	server := startServer(t, tmux, filepath.Join(dir, "tmux.sock"))
	held := exec.Command("sleep", "3600")
	held.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // out of the reach of a kill sent to this process group
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	if err := Hold(dir, held.Process.Pid, held.Args[0]); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString(strconv.Itoa(server) + " " + strconv.Itoa(held.Process.Pid) + " " + dir + "\n")
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
}

func TestTheLeashKillsServersWhenTheTestProcessDies(t *testing.T) {
	needTmux(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeashChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), leashChild+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	_ = cmd.Wait()
	f := strings.Fields(line)
	if len(f) != 3 {
		t.Fatalf("the child printed %q, want its server pid, held pid and directory", line)
	}
	server, _ := strconv.Atoi(f[0])
	held, _ := strconv.Atoi(f[1])
	dir := f[2]
	defer func() {
		_ = syscall.Kill(server, syscall.SIGKILL)
		_ = syscall.Kill(held, syscall.SIGKILL)
		_ = os.RemoveAll(dir)
	}()
	if !waitExit(server, exitBound) {
		t.Errorf("the tmux server (pid %d) of a test process that died is still running", server)
	}
	if !waitExit(held, exitBound) {
		t.Errorf("the held process (pid %d) of a test process that died is still running", held)
	}
}

// serverPid is the pid of the server listening on sock, if one answers.
func serverPid(tmux, sock string) (int, bool) {
	out, err := exec.Command(tmux, "-S", sock, "list-sessions", "-F", "#{pid}").Output()
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	pid, err := strconv.Atoi(first)
	return pid, err == nil && pid > 0
}
