package tmuxtest

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// movesPanesFromTheChild reports whether tmux moves each new pane into a systemd scope from the pane's child before
// its exec, as tmux 3.6 built with systemd support does: the binary carries that code's messages.
func movesPanesFromTheChild(t *testing.T, tmux string) bool {
	t.Helper()
	path, err := exec.LookPath(tmux)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(bin, []byte("tmux-spawn-")) && bytes.Contains(bin, []byte("waiting for cgroup allocation"))
}

// The flake in TestASessionTheSnapshotLeavesOutIsStillLive, made to happen every time. A session bus that takes the
// connection and never answers holds a new pane's child in its move into a scope, before its exec and with every
// signal blocked, until the test closes the connection: the window CI's slow systemd left open. The server is killed
// meanwhile, so the child is detached with the server's command line when the teardown looks, as it was on CI.
func TestAPaneStillMovingIntoItsScopeWhenItsServerIsKilledIsNotALeak(t *testing.T) {
	tmux := needTmux(t)
	if !movesPanesFromTheChild(t, tmux) {
		t.Skip("this tmux does not move its panes into systemd scopes from the pane's child")
	}
	dir, err := os.MkdirTemp("/tmp", "ts")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// Not under dir: Settle and Reap look for tmux sockets there.
	busDir, err := os.MkdirTemp("/tmp", "tb")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(busDir) }()
	busPath := filepath.Join(busDir, "bus")
	bus, err := net.Listen("unix", busPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bus.Close() }()

	sock := filepath.Join(dir, "t.sock")
	cmd := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", "s", "tail", "-f", "/dev/null")
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=")
	}), "DBUS_SESSION_BUS_ADDRESS=unix:path="+busPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start tmux: %v\n%s", err, out)
	}
	server, ok := serverPid(tmux, sock)
	if !ok {
		t.Fatal("the server started but does not answer")
	}
	defer func() { _ = unix.Kill(server, unix.SIGKILL) }()
	conn, err := bus.Accept() // the pane's child, in its move
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pane := peerPid(t, conn.(*net.UnixConn))
	defer func() { _ = unix.Kill(pane, unix.SIGKILL) }()

	if out, err := exec.Command(tmux, "-S", sock, "kill-server").CombinedOutput(); err != nil {
		t.Fatalf("kill-server: %v\n%s", err, out)
	}
	if !waitExit(server, exitBound) {
		t.Fatalf("the server (pid %d) is still running after kill-server", server)
	}

	defer func(f func([]Proc)) { settleScanned = f }(settleScanned)
	settleScanned = func(left []Proc) {
		// What the flake saw, and reported as a leak: the child, detached now, still has the server's command line.
		if !slices.ContainsFunc(left, func(p Proc) bool { return p.Pid == pane }) {
			t.Errorf("Settle's scan = %v, want the pane's child (pid %d), still in its move", left, pane)
		}
		// The move fails once the bus hangs up, and the child then dies of the hangup its server's exit sent it.
		_ = conn.Close()
	}
	if leaked := Settle(dir); len(leaked) > 0 {
		t.Errorf("a pane's child that dies once its move ends counted as a leak: %q", leaked)
	}
	if !waitExit(pane, 0) {
		t.Errorf("the pane's child (pid %d) is still running after Settle", pane)
	}
}

func peerPid(t *testing.T, c *net.UnixConn) int {
	t.Helper()
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) { cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		t.Fatal(err)
	}
	if credErr != nil {
		t.Fatal(credErr)
	}
	return int(cred.Pid)
}
