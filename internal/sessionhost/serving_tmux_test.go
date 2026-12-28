//go:build !windows

package sessionhost

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestTheStatusSignalsWhenASecondServerStopsAnswering(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.run()
	r.awaitReady()
	startOnFleet(t, r.ctx, r.host, "alpha", "a")
	startOnFleet(t, r.ctx, r.host, "beta", "b")

	r.stop(r.sock("alpha"))
	awaitStatus(t, r.host, HostNotAnswering)
	_, changed, _ := StatusOf(r.host)
	r.stop(r.sock("beta"))

	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("no change was signaled")
	}
	if got := NotAnsweringOf(r.host); len(got) != 2 {
		t.Errorf("not answering = %+v, want both fleets", got)
	}
}

// Not parallel: it replaces the process listing.
func TestARefusedSocketIsNotReadAsNoServerWhenProcessesCannotBeListed(t *testing.T) {
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	listed := listProcesses
	t.Cleanup(func() { listProcesses = listed })
	listProcesses = func(context.Context) ([]byte, error) { return nil, errors.New("no process listing") }

	if _, err := OpenAt(tmux, sock).HasSession(t.Context(), "p"); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("HasSession = %v, want ErrNoAnswer", err)
	}
}

func TestAClientLeftFromADeadServerDoesNotKeepItsSocketFromBeingServedAgain(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	serve(t, tmux, sock, "old")
	server := ownServerPID(t, tmux, sock)
	client := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "-C", "attach-session", "-t", "old")
	stdin, err := client.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := client.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Process.Kill()
		_ = stdin.Close()
		_ = client.Wait()
	})
	// Its first line says it has reached the server.
	if _, err := stdout.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := client.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	// Open from before the kill, so its end of file is the server's exit.
	held, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if err := syscall.Kill(server, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = held.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := held.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("the server outlived SIGKILL")
	}

	ops := OpenAt(tmux, sock)
	if _, err := ops.StartSession(t.Context(), SessionSpec{Name: "new", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Fatalf("StartSession after the server died: %v", err)
	}
}
