//go:build !windows

package sessionhost

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// routedHost is a running SessionHost on its own home with two fleets.
func routedHost(t *testing.T) (home string, h SessionHost, ctx context.Context) {
	t.Helper()
	tmux := needTmux(t)
	home, _ = tmuxRig(t, tmux)
	fleets := func() []string { return []string{"alpha", "beta"} }
	h = Start(home, fleets)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-h.Ready():
	case <-ctx.Done():
		t.Fatal("the host was not ready")
	}
	return home, h, ctx
}

func startOnFleet(t *testing.T, ctx context.Context, h SessionHost, fleet, name string) PaneID {
	t.Helper()
	pane, err := h.StartSession(ctx, SessionSpec{Name: name, Fleet: fleet, Dir: t.TempDir(), Options: [][2]string{{"name", name}}, Argv: []string{"/bin/cat"}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession(%q) on %q: %v", name, fleet, err)
	}
	return pane
}

// A stopped server accepts no call, like a hung one.
func TestSyncSessionIsNotHeldByAHungServer(t *testing.T) {
	home, h, ctx := routedHost(t)
	pane := startOnFleet(t, ctx, h, "alpha", "a")
	startOnFleet(t, ctx, h, "beta", "b")
	sock, err := FleetSocket(home, "beta", []string{"alpha", "beta"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("tmux", "-S", sock, "display-message", "-p", "#{pid}").Output()
	if err != nil {
		t.Fatalf("beta has no server of its own: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGCONT) })

	if err := h.SetOptions(ctx, PaneTarget(pane), []Option{{Name: "title", Value: "written"}}); err != nil {
		t.Fatalf("SetOptions: %v", err)
	}
	if err := h.SyncSession(ctx, "a"); err != nil {
		t.Fatalf("SyncSession with another server hung: %v", err)
	}
	sessions, _ := h.Snapshot()
	for _, s := range sessions {
		if s.Name == "a" && s.Options["title"] == "written" {
			return
		}
	}
	t.Errorf("Snapshot after SyncSession does not show the write: %+v", sessions)
}

// dropOn serves sock by closing each connection: a server that gives no answer, at once.
func dropOn(t *testing.T, sock string) {
	t.Helper()
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
}

// A silent server may hold the name, so a miss elsewhere is no answer, while a hit elsewhere still is.
// It holds no launch elsewhere (ADR 0070, amended).
func TestOpsNameLookupWithASilentServer(t *testing.T) {
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ops := Open(home, nil)
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "here", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "x", Fleet: "alpha", Dir: t.TempDir(), Argv: []string{"/bin/cat"}}); err == nil {
		t.Error("StartSession into a fleet with no fleet list succeeded")
	}
	dir := filepath.Join(home, "tmux")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dropOn(t, filepath.Join(dir, "silent.sock"))

	if ok, err := ops.HasSession(ctx, "here"); err != nil || !ok {
		t.Errorf("HasSession of a session on an answering server = %v, %v", ok, err)
	}
	if ok, err := ops.HasSession(ctx, "nobody"); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("HasSession of a name no answering server holds = %v, %v; want ErrHostUnavailable", ok, err)
	}
	if err := ops.KillSession(ctx, "nobody"); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("KillSession of it = %v, want ErrHostUnavailable", err)
	}
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "later", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Errorf("StartSession with an unrelated server silent: %v", err)
	}
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "here", Dir: t.TempDir(), Argv: []string{"/bin/cat"}}); !errors.Is(err, ErrSessionExists) {
		t.Errorf("StartSession of a held name = %v, want ErrSessionExists", err)
	}
}
