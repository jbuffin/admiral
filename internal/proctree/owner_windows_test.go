package proctree_test

// The real TCP table and processes: a child of this test listens, so the two ends have different PIDs.

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/proctree"
)

const listenEnv = "PROCTREE_LISTEN"

// TestHelperListens is the listening child process, and does nothing in a normal run.
func TestHelperListens(t *testing.T) {
	addr := os.Getenv(listenEnv)
	if addr == "" {
		return
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("port %d\n", ln.Addr().(*net.TCPAddr).Port)
	go func() {
		var held []net.Conn // a collected connection closes and leaves the table
		for {
			c, err := ln.Accept()
			held = append(held, c)
			if err != nil {
				return
			}
			fmt.Println("accepted")
		}
	}()
	_, _ = io.Copy(io.Discard, os.Stdin)
}

type listener struct {
	pid, port int
	said      *bufio.Reader
}

func (l listener) line(t *testing.T) string {
	t.Helper()
	s, err := l.said.ReadString('\n')
	if err != nil {
		t.Fatal("the listening child:", err)
	}
	return strings.TrimSpace(s)
}

func listenInChild(t *testing.T, addr string) listener {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperListens$")
	cmd.Env = append(os.Environ(), listenEnv+"="+addr)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	l := listener{pid: cmd.Process.Pid, said: bufio.NewReader(out)}
	first := l.line(t)
	if l.port, err = strconv.Atoi(strings.TrimPrefix(first, "port ")); err != nil {
		t.Fatalf("the listening child said %q", first)
	}
	return l
}

// connect dials the child over 127.0.0.1 and returns this end's address once the child has accepted.
func (l listener) connect(t *testing.T) netip.AddrPort {
	t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(l.port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if got := l.line(t); got != "accepted" {
		t.Fatalf("the listening child said %q, want accepted", got)
	}
	return c.LocalAddr().(*net.TCPAddr).AddrPort()
}

func paneOf(t *testing.T, pid int) proctree.PaneProcess {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	var made, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &made, &exited, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	return proctree.PaneProcess{PID: pid, Created: time.Unix(0, made.Nanoseconds())}
}

func TestWindowsFindsAConnectionAcceptedUnderThePane(t *testing.T) {
	for name, addr := range map[string]string{"IPv4": "127.0.0.1:0", "dual-stack": "[::]:0"} {
		t.Run(name, func(t *testing.T) {
			server, sibling := listenInChild(t, addr), listenInChild(t, "127.0.0.1:0")
			client := server.connect(t)
			self, child := paneOf(t, os.Getpid()), paneOf(t, server.pid)
			for of, pane := range map[string]proctree.PaneProcess{"the pane is the parent": self, "the pane is the server": child} {
				if got := proctree.ConnectionOwner(server.port, client, pane); got != proctree.OwnerPane {
					t.Errorf("%s: ConnectionOwner = %d, want the pane's (%d)", of, got, proctree.OwnerPane)
				}
			}
			got := proctree.ConnectionOwner(server.port, client, paneOf(t, sibling.pid))
			if got != proctree.OwnerOther && got != proctree.OwnerUnknown {
				t.Errorf("a server outside the pane's tree: ConnectionOwner = %d, want it not owned", got)
			}
			if got := proctree.ConnectionOwner(server.port, client, proctree.PaneProcess{PID: self.PID}); got != proctree.OwnerUnknown {
				t.Errorf("no creation time: ConnectionOwner = %d, want can't tell (%d)", got, proctree.OwnerUnknown)
			}
		})
	}
}

func TestWindowsFindsAListenerUnderThePaneBeforeConnecting(t *testing.T) {
	for name, addr := range map[string]string{"IPv4": "127.0.0.1:0", "IPv6": "[::1]:0", "dual-stack": "[::]:0"} {
		t.Run(name, func(t *testing.T) {
			server, sibling := listenInChild(t, addr), listenInChild(t, "127.0.0.1:0")
			if got := proctree.ListenerOwner(server.port, paneOf(t, os.Getpid())); got != proctree.OwnerPane {
				t.Errorf("ListenerOwner = %d, want the pane's (%d)", got, proctree.OwnerPane)
			}
			got := proctree.ListenerOwner(server.port, paneOf(t, sibling.pid))
			if got != proctree.OwnerOther && got != proctree.OwnerUnknown {
				t.Errorf("a listener outside the pane's tree: ListenerOwner = %d, want it not owned", got)
			}
		})
	}
}
