package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"syscall"
	"testing"
)

// Windows' two "port taken" errors, by number so these tests run on every platform.
const (
	wsaEACCES     = syscall.Errno(10013)
	wsaEADDRINUSE = syscall.Errno(10048)
)

// linuxBinds answers like Linux: a wildcard bind fails while anything holds the port, loopback included, and a
// non-loopback address fails while lanTaken is set.
type linuxBinds struct {
	lanTaken bool
	lan      net.IP
	refusal  syscall.Errno // EADDRINUSE when zero
}

func (b *linuxBinds) bind(addr string) (net.Listener, error) {
	host, port, _ := net.SplitHostPort(addr)
	refusal := b.refusal
	if refusal == 0 {
		refusal = syscall.EADDRINUSE
	}
	busy := &net.OpError{Op: "listen", Net: "tcp", Addr: &net.TCPAddr{Port: 0}, Err: refusal}
	switch {
	case host == b.lan.String():
		if b.lanTaken {
			return nil, busy
		}
		return net.Listen("tcp", "127.0.0.1:0")
	case host == "" || host == "0.0.0.0":
		if probe, err := net.Listen("tcp", "127.0.0.1:"+port); err != nil || b.lanTaken {
			busy.Addr = tcpAddr(addr)
			return nil, busy
		} else {
			probe.Close()
		}
	}
	return net.Listen("tcp", addr)
}

func tcpAddr(s string) net.Addr { a, _ := net.ResolveTCPAddr("tcp", s); return a }

func moveRig(t *testing.T, b *linuxBinds) (*listener, net.Listener, string) {
	t.Helper()
	old, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Close() })
	addr := old.Addr().String()
	l := newListener(old, addr, false)
	l.bind = b.bind
	l.hostIPs = func() []net.IP { return []net.IP{b.lan} }
	l.serveWith(&http.Server{Handler: http.NotFoundHandler()})
	l.start()
	t.Cleanup(func() { l.srv.Close() })
	_, port, _ := net.SplitHostPort(addr)
	return l, old, "0.0.0.0:" + port
}

func TestAMoveRefusedOnAnotherAddressNeverClosesTheLoopbackListener(t *testing.T) {
	b := &linuxBinds{lanTaken: true, lan: net.ParseIP("192.0.2.7")}
	l, old, want := moveRig(t, b)

	l.Move(want)

	if err := l.Err(); err == nil || !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("Err() = %v, want the refused bind", err)
	}
	if len(l.retired) != 0 || l.ln != old {
		t.Errorf("the move retired the loopback listener (retired %d, same listener %v)", len(l.retired), l.ln == old)
	}
	if c, err := net.Dial("tcp", l.Addr()); err != nil {
		t.Errorf("loopback refused a dial after the failed move: %v", err)
	} else {
		c.Close()
	}
}

func TestAMoveToTheWildcardOnALinuxHostRetiresLoopbackOnlyWhenEveryOtherAddressIsFree(t *testing.T) {
	b := &linuxBinds{lan: net.ParseIP("192.0.2.7")}
	l, _, want := moveRig(t, b)

	l.Move(want)

	if err := l.Err(); err != nil {
		t.Fatalf("Err() = %v, want the move to succeed", err)
	}
	if l.Addr() != want {
		t.Errorf("Addr() = %q, want %q", l.Addr(), want)
	}
}

func TestAMoveWindowsRefusesForAnotherAddressNeverClosesTheLoopbackListener(t *testing.T) {
	for name, refusal := range map[string]syscall.Errno{"WSAEADDRINUSE": wsaEADDRINUSE, "WSAEACCES": wsaEACCES} {
		t.Run(name, func(t *testing.T) {
			b := &linuxBinds{lanTaken: true, lan: net.ParseIP("192.0.2.7"), refusal: refusal}
			l, old, want := moveRig(t, b)

			l.Move(want)

			if err := l.Err(); !errors.Is(err, refusal) {
				t.Errorf("Err() = %v, want the refused bind", err)
			}
			if len(l.retired) != 0 || l.ln != old {
				t.Errorf("the move retired the loopback listener (retired %d, same listener %v)", len(l.retired), l.ln == old)
			}
			wantServed(t, l.Addr())
		})
	}
}

func TestAMoveToTheWildcardOnALinuxHostHappensOverALiveConnection(t *testing.T) {
	b := &linuxBinds{lan: net.ParseIP("192.0.2.7")}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	l := serveRig(t, ln, ln.Addr().String())
	l.bind = b.bind
	_, port, _ := net.SplitHostPort(l.Addr())
	openLive(t, port)

	l.Move("0.0.0.0:" + port)

	if err := l.Err(); err != nil || l.Addr() != "0.0.0.0:"+port {
		t.Errorf("Addr() = %q, Err() = %v, want the move", l.Addr(), err)
	}
}

// heldListener knows whether it, or a connection it accepted, is still open.
type heldListener struct {
	net.Listener
	mu     sync.Mutex
	closed bool
	open   int
}

func (h *heldListener) Accept() (net.Conn, error) {
	c, err := h.Listener.Accept()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open++
	return &heldConn{Conn: c, from: h}, nil
}

func (h *heldListener) Close() error {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	return h.Listener.Close()
}

func (h *heldListener) busy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed || h.open > 0
}

type heldConn struct {
	net.Conn
	from *heldListener
	once sync.Once
}

func (c *heldConn) Close() error {
	c.once.Do(func() {
		c.from.mu.Lock()
		defer c.from.mu.Unlock()
		c.from.open--
	})
	return c.Conn.Close()
}

// serveRig serves ln as Admiral's listener on addr; /live hands its connection over, as a WebSocket does.
func serveRig(t *testing.T, ln net.Listener, addr string) *listener {
	t.Helper()
	var mu sync.Mutex
	var hijacked []net.Conn
	mux := http.NewServeMux()
	mux.HandleFunc("/live", func(w http.ResponseWriter, _ *http.Request) {
		c, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		hijacked = append(hijacked, c)
		mu.Unlock()
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\n\r\n")
		_ = buf.Flush()
	})
	l := newListener(ln, addr, false)
	l.hostIPs = func() []net.IP { return nil }
	l.serveWith(&http.Server{Handler: mux})
	l.start()
	t.Cleanup(func() {
		_ = l.srv.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range hijacked {
			_ = c.Close()
		}
	})
	return l
}

func openLive(t *testing.T, port string) {
	t.Helper()
	c, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := io.WriteString(c, "GET /live HTTP/1.1\r\nHost: admiral\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}

// wantServed asks the port of addr over a new connection to loopback.
func wantServed(t *testing.T, addr string) {
	t.Helper()
	_, port, _ := net.SplitHostPort(addr)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		t.Errorf("nothing answers on port %s: %v", port, err)
		return
	}
	resp.Body.Close()
}

// exclusiveRig is a listener on fromHost whose port Windows refuses, with refusal, while that listener or a connection
// it accepted is open. Every socket stands on loopback.
func exclusiveRig(t *testing.T, fromHost, toHost string, refusal syscall.Errno) (l *listener, from, to string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := &heldListener{Listener: ln}
	t.Cleanup(func() { held.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	from, to = net.JoinHostPort(fromHost, port), net.JoinHostPort(toHost, port)
	l = serveRig(t, held, from)
	l.bind = func(addr string) (net.Listener, error) {
		if held.busy() {
			return nil, &net.OpError{Op: "listen", Net: "tcp", Addr: tcpAddr(addr), Err: refusal}
		}
		return net.Listen("tcp", "127.0.0.1:"+port)
	}
	return l, from, to
}

func TestAMoveWindowsRefusesOverItsOwnListenerStillHappens(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string
		refusal  syscall.Errno
	}{
		"loopback to wildcard, WSAEADDRINUSE": {"127.0.0.1", "0.0.0.0", wsaEADDRINUSE},
		"loopback to wildcard, WSAEACCES":     {"127.0.0.1", "0.0.0.0", wsaEACCES},
		"wildcard to loopback, WSAEADDRINUSE": {"0.0.0.0", "127.0.0.1", wsaEADDRINUSE},
		"wildcard to loopback, WSAEACCES":     {"0.0.0.0", "127.0.0.1", wsaEACCES},
	} {
		t.Run(name, func(t *testing.T) {
			l, _, to := exclusiveRig(t, c.from, c.to, c.refusal)

			l.Move(to)

			if err := l.Err(); err != nil || l.Addr() != to {
				t.Errorf("Addr() = %q, Err() = %v, want the move to %q", l.Addr(), err, to)
			}
			wantServed(t, to)
		})
	}
}

// wantStillServing is the outcome of a move with a live connection: it happened, or the old address stayed and says why.
func wantStillServing(t *testing.T, l *listener, from, to string) {
	t.Helper()
	select {
	case err := <-l.fatal:
		t.Fatalf("the move ended the server: %v", err)
	default:
	}
	addr, err := l.Addr(), l.Err()
	if !(addr == to && err == nil) && !(addr == from && err != nil) {
		t.Errorf("Addr() = %q, Err() = %v, want %q with no error or %q with one", addr, err, to, from)
	}
	wantServed(t, addr)
}

func TestAMoveWithALiveConnectionNeverEndsTheServer(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string
		refusal  syscall.Errno
	}{
		"loopback to wildcard": {"127.0.0.1", "0.0.0.0", wsaEADDRINUSE},
		"wildcard to loopback": {"0.0.0.0", "127.0.0.1", wsaEACCES},
	} {
		t.Run(name, func(t *testing.T) {
			l, from, to := exclusiveRig(t, c.from, c.to, c.refusal)
			_, port, _ := net.SplitHostPort(from)
			openLive(t, port)

			l.Move(to)

			wantStillServing(t, l, from, to)
		})
	}
}
