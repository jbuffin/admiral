//go:build !windows

package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return uint64(fi.Sys().(*syscall.Stat_t).Ino)
}

// frozen is a stopped server of the test's own on sock, killed by kill or on cleanup.
func frozen(t *testing.T, tmux, sock string) (kill func()) {
	t.Helper()
	serve(t, tmux, sock, "p")
	pid := ownServerPID(t, tmux, sock)
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	kill = sync.OnceFunc(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	t.Cleanup(kill)
	return kill
}

// connectUpTo makes at most n connections nothing will accept, and returns how many the backlog took.
func connectUpTo(sock string, n int) int {
	for i := range n {
		c, err := net.Dial("unix", sock)
		if err != nil {
			return i
		}
		// A closed connection still holds its slot until it is accepted.
		_ = c.Close()
	}
	return n
}

// oneSlotLeft freezes a server on sock with room for a single connection more.
func oneSlotLeft(t *testing.T, tmux, sock string) (kill func()) {
	t.Helper()
	_, probe := tmuxRig(t, tmux)
	frozen(t, tmux, probe)
	const most = 1 << 17
	slots := connectUpTo(probe, most)
	if slots == most {
		t.Fatalf("the backlog took %d connections and never filled", slots)
	}
	kill = frozen(t, tmux, sock)
	if got := connectUpTo(sock, slots-1); got != slots-1 {
		t.Fatalf("the backlog took %d connections, want %d", got, slots-1)
	}
	return kill
}

func TestAStartThatTakesTheLastBacklogSlotLeavesTheLiveServerItsSocket(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(t *testing.T, tmux, sock string, kill func()){
		"a start": func(t *testing.T, tmux, sock string, _ func()) {
			if err := NewServer(tmux, sock).StartDetached("new", 80, 24, nil, []string{"/bin/cat"}); err == nil {
				t.Error("the start succeeded beside a live server that refuses")
			}
		},
		"the control client": func(t *testing.T, tmux, sock string, kill func()) {
			h := New(tmux, sock)
			// Linux holds the client in connect where macOS refuses it, so only the bound ends the wait there.
			h.bound = (&limit{expired: map[string]bool{sock: true}}).bound
			held := make(chan struct{})
			h.HoldReconnect = func(ctx context.Context) {
				close(held)
				<-ctx.Done()
			}
			ctx, cancel := context.WithCancel(context.Background())
			ran := make(chan struct{})
			go func() { defer close(ran); h.Run(ctx) }()
			t.Cleanup(func() { cancel(); <-ran })
			got, changed := h.stalls.list()
			if len(got) == 0 {
				select {
				case <-changed:
					got, _ = h.stalls.list()
				case <-time.After(30 * time.Second):
				}
			}
			if len(got) != 1 {
				t.Fatalf("servers that stopped answering = %v, want the one on the socket", got)
			}
			// A client still waiting is released by its server's death, and without -N would then start another.
			kill()
			select {
			case <-held:
			case <-time.After(30 * time.Second):
				t.Fatal("the client never gave up")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			_, sock := tmuxRig(t, tmux)
			kill := oneSlotLeft(t, tmux, sock)
			before := inode(t, sock)

			start(t, tmux, sock, kill)

			if after := inode(t, sock); after != before {
				t.Errorf("the socket was replaced: inode %d, was %d", after, before)
			}
			stillRefusing(t, sock, name)
		})
	}
}

func TestASocketIsReplacedThoughAShellNamesItInItsArguments(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	deadSocket(t, sock)
	shell := exec.Command("/bin/sh", "-c", "read -r _", "sh", "tmux", "-S", sock)
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := shell.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = shell.Wait() })

	if _, err := OpenAt(tmux, sock).StartSession(t.Context(), SessionSpec{Name: "new", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}); err != nil {
		t.Fatalf("StartSession on a dead socket: %v", err)
	}
}

// Not parallel: it sets the locale.
func TestALiveServerOnANonASCIISocketPathIsFoundWhateverTheLocale(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	sock := filepath.Join(home, "josé.sock")
	refusing(t, tmux, sock)

	if _, err := OpenAt(tmux, sock).HasSession(t.Context(), "p"); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("HasSession = %v, want ErrNoAnswer", err)
	}
}

func TestARefusalNamesTheServerAndTheProcessStillServingIt(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	sock := r.sock("")
	serve(t, r.tmux, sock, "p")
	pid := ownServerPID(t, r.tmux, sock)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	deadSocket(t, sock)
	process := fmt.Sprintf("process %d", pid)

	_, err := OpenAt(r.tmux, sock).HasSession(r.ctx, "p")
	says(t, "HasSession", err, sock, process)

	r.run()
	awaitStatus(t, r.host, HostNotAnswering)
	soon, done := context.WithTimeout(r.ctx, 8*time.Second)
	defer done()
	_, err = r.host.StartSession(soon, SessionSpec{Name: "new", Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
	says(t, "StartSession", err, "Station tmux server", process)
}

func TestARefusalNamesAFleetWhoseSocketIsHashedByItsKey(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	ops := newTmuxOps(home, func() []string { return []string{"alpha", "Alpha"} })
	h := hostOver(ops)
	sock, err := h.fleetSocket("Alpha")
	if err != nil {
		t.Fatal(err)
	}
	h.stalls.mark(sock, nil)

	says(t, "Capture", h.stalls.err(sock), "Alpha Fleet tmux server")
}

func TestACallByServerIsRefusedAtOnceOnAStuckServer(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.run()
	r.awaitReady()
	startOnFleet(t, r.ctx, r.host, "alpha", "a")
	sock := r.sock("alpha")
	r.stop(sock)
	awaitStatus(t, r.host, HostNotAnswering)
	calls := len(r.fake.Calls(sock))

	_, err := OpsAt(r.host, r.fake.Path, sock).HasSession(r.ctx, "a")
	refused(t, "HasSession", err)
	refused(t, "the station's list", StalledAt(r.host, sock))

	if after := r.fake.Calls(sock); len(after) != calls {
		t.Errorf("a refused call started a tmux client: %q", after[calls:])
	}
}

func says(t *testing.T, what string, err error, words ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s succeeded, want a refusal", what)
		return
	}
	for _, want := range words {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %q, want it to say %q", what, err, want)
		}
	}
}

func TestAnAttachToADeadSocketStartsNoServer(t *testing.T) {
	t.Parallel()
	for name, attach := range map[string]func(t *testing.T, tmux, sock string){
		"a view's client": func(t *testing.T, tmux, sock string) {
			c, err := attachControl(tmux, sock, "p", func(string) {})
			if err != nil {
				return
			}
			select {
			case <-c.Done():
			case <-time.After(10 * time.Second):
				t.Error("the client did not end")
			}
			c.Close()
		},
		"the focus primer": func(t *testing.T, tmux, sock string) {
			NewServer(tmux, sock).primeFocus("p")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			_, sock := tmuxRig(t, tmux)
			deadSocket(t, sock)
			before := inode(t, sock)

			attach(t, tmux, sock)

			if fi, err := os.Lstat(sock); err != nil || uint64(fi.Sys().(*syscall.Stat_t).Ino) != before {
				t.Errorf("a server was started on the dead socket: %v", err)
			}
		})
	}
}
