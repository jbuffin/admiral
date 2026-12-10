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

func TestFleetStartBeforeRunIsRefusedAtOnce(t *testing.T) {
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	h := Start(home, func() []string { return []string{"alpha"} })
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a start that waits for anything answers with the context's error
	if _, err := h.StartSession(ctx, SessionSpec{Name: "a", Fleet: "alpha", Dir: t.TempDir(), Argv: []string{"/bin/cat"}}); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("StartSession on a fleet before Run = %v, want ErrHostUnavailable", err)
	}
}

// A listed server that is silent may still hold the name, so a lone hit beside it is no answer.
func TestNameLookupBesideASilentListedServer(t *testing.T) {
	tmux := needTmux(t)
	home, sock := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := Open(home, nil).StartSession(ctx, SessionSpec{Name: "here", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	dir := filepath.Join(home, "tmux")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	silent := filepath.Join(dir, "silent.sock")
	dropOn(t, silent)
	title := []Option{{Name: "title", Value: "written"}}

	o := newTmuxOps(home, nil)
	o.listed = func(string) []string { return []string{sock, silent} }
	if err := o.SetOptions(ctx, SessionTarget("here"), title); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("SetOptions beside a silent listed server = %v, want ErrHostUnavailable", err)
	}
	if got, err := o.ReadOption(ctx, SessionTarget("here"), "title"); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("ReadOption beside a silent listed server = %q, %v; want ErrHostUnavailable", got, err)
	}
	o.listed = nil // the silent server is now an unrelated one
	if got, err := o.ReadOption(ctx, SessionTarget("here"), "title"); err != nil || got != "" {
		t.Errorf("title after the refused write = %q, %v", got, err)
	}
	if err := o.SetOptions(ctx, SessionTarget("here"), title); err != nil {
		t.Errorf("SetOptions with an unrelated server silent: %v", err)
	}
}

// A silent station has not been read, so it may hold any name.
func TestOpsNameLookupWithASilentStation(t *testing.T) {
	tmux := needTmux(t)
	home, station := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir, err := EnsureTmuxDir(home)
	if err != nil {
		t.Fatal(err)
	}
	fleet := filepath.Join(dir, "alpha.sock")
	if out, err := exec.Command(tmux, "-f", "/dev/null", "-S", fleet, "new-session", "-d", "-s", "p", "/bin/cat").CombinedOutput(); err != nil {
		t.Fatalf("planting: %v: %s", err, out)
	}
	dropOn(t, station)
	if err := Open(home, nil).KillSession(ctx, "p"); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("KillSession with a silent station = %v, want ErrHostUnavailable", err)
	}
	if err := exec.Command(tmux, "-S", fleet, "has-session", "-t", "=p").Run(); err != nil {
		t.Errorf("the refused kill ended p: %v", err)
	}
}

// An unrelated hung server holds no name (ADR 0070), a fleet session's included.
func TestOpsWritesToAFleetSessionBesideAnUnrelatedSilentServer(t *testing.T) {
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ops := Open(home, nil)
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "here", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	dir, err := EnsureTmuxDir(home)
	if err != nil {
		t.Fatal(err)
	}
	fleet := filepath.Join(dir, "alpha.sock")
	if out, err := exec.Command(tmux, "-f", "/dev/null", "-S", fleet, "new-session", "-d", "-s", "p", "/bin/cat").CombinedOutput(); err != nil {
		t.Fatalf("planting: %v: %s", err, out)
	}
	dropOn(t, filepath.Join(dir, "silent.sock"))
	if err := ops.SetOptions(ctx, SessionTarget("p"), []Option{{Name: "title", Value: "written"}}); err != nil {
		t.Fatalf("SetOptions on a fleet session with an unrelated server silent: %v", err)
	}
	if got, err := ops.ReadOption(ctx, SessionTarget("p"), "title"); err != nil || got != "written" {
		t.Errorf("title = %q, %v; want written", got, err)
	}
}
