package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// standIn is a listener on a port of its own: a fake bind that reuses a released port can lose it to another process.
func standIn() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }

// linuxBinds answers like Linux: a wildcard bind fails while anything holds the port, loopback included, and a
// non-loopback address fails while lanTaken is set.
type linuxBinds struct {
	lanTaken bool
	lan      net.IP
	refusal  syscall.Errno // EADDRINUSE when zero
	loopback *heldListener // the listener a wildcard bind collides with
}

func (b *linuxBinds) bind(addr string) (net.Listener, error) {
	host, _, _ := net.SplitHostPort(addr)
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
	case host == "" || host == "0.0.0.0":
		if b.loopback.listening() || b.lanTaken {
			busy.Addr = tcpAddr(addr)
			return nil, busy
		}
	}
	return standIn()
}

func tcpAddr(s string) net.Addr { a, _ := net.ResolveTCPAddr("tcp", s); return a }

func moveRig(t *testing.T, b *linuxBinds) (*listener, net.Listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := &heldListener{Listener: ln}
	b.loopback = old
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
	b.loopback = &heldListener{Listener: ln}
	l := serveRig(t, b.loopback, ln.Addr().String())
	l.bind = b.bind
	_, port, _ := net.SplitHostPort(l.Addr())
	openLive(t, port)

	l.Move("0.0.0.0:" + port)

	if err := l.Err(); err != nil || l.Addr() != "0.0.0.0:"+port {
		t.Errorf("Addr() = %q, Err() = %v, want the move", l.Addr(), err)
	}
}

// heldListener knows whether it, or a connection it accepted, still holds the port.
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

func (h *heldListener) listening() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed
}

func (h *heldListener) busy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed || h.open > 0
}

// heldConn holds the port until it is reset or its client hung up first: a graceful close leaves the port to the client.
type heldConn struct {
	net.Conn
	from       *heldListener
	once       sync.Once
	free, gone atomic.Bool
}

func (c *heldConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
		c.gone.Store(true)
	}
	return n, err
}

func (c *heldConn) SetLinger(sec int) error {
	c.free.Store(sec == 0)
	return c.Conn.(*net.TCPConn).SetLinger(sec)
}

func (c *heldConn) Close() error {
	if c.free.Load() || c.gone.Load() {
		c.once.Do(func() {
			c.from.mu.Lock()
			defer c.from.mu.Unlock()
			c.from.open--
		})
	}
	return c.Conn.Close()
}

// bind refuses with refusal while h holds the port, and otherwise stands in.
func (h *heldListener) bind(refusal syscall.Errno) func(string) (net.Listener, error) {
	return func(addr string) (net.Listener, error) {
		if h.busy() {
			return nil, bindRefused(addr, refusal)
		}
		return standIn()
	}
}

func bindRefused(addr string, refusal syscall.Errno) error {
	return &net.OpError{Op: "listen", Net: "tcp", Addr: tcpAddr(addr), Err: refusal}
}

var fired = func() <-chan time.Time {
	c := make(chan time.Time)
	close(c)
	return c
}()

// handClock ends every wait at once but the one between a waiting move's tries, which the test ticks.
func handClock(l *listener) chan<- time.Time {
	tick := make(chan time.Time)
	l.after = func(d time.Duration) <-chan time.Time {
		if d == waitStep {
			return tick
		}
		return fired
	}
	return tick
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

// openLive takes a connection over and then reads nothing and never closes, as a sleeping device does.
func openLive(t *testing.T, port string) *bufio.Reader {
	t.Helper()
	c, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := io.WriteString(c, "GET /live HTTP/1.1\r\nHost: admiral\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	return r
}

// openIdle gets one answer and then leaves the connection alone.
func openIdle(t *testing.T, port string) *bufio.Reader {
	t.Helper()
	c, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: admiral\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	return r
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

// wantServing asks l's current socket, which after a move stands on a port other than l.Addr's.
func wantServing(t *testing.T, l *listener) {
	t.Helper()
	l.mu.Lock()
	addr := l.ln.Addr().String()
	l.mu.Unlock()
	wantServed(t, addr)
}

// exclusiveRig is a listener on fromHost whose port Windows refuses, with refusal, while that listener or a connection
// it accepted holds it. Every socket stands on loopback.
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
	l.bind = held.bind(refusal)
	handClock(l)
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
			narrowed := false
			l.narrowed = func() { narrowed = true }

			l.Move(to)

			if want := c.to == "127.0.0.1"; narrowed != want {
				t.Errorf("narrowed ran = %v, want %v", narrowed, want)
			}

			if err := l.Err(); err != nil || l.Addr() != to {
				t.Errorf("Addr() = %q, Err() = %v, want the move to %q", l.Addr(), err, to)
			}
			wantServing(t, l)
		})
	}
}

// wantMoved is the outcome of a move with a live connection: it happened, and the server answers there.
func wantMoved(t *testing.T, l *listener, to string) {
	t.Helper()
	select {
	case err := <-l.fatal:
		t.Fatalf("the move ended the server: %v", err)
	default:
	}
	if addr, err := l.Addr(), l.Err(); addr != to || err != nil {
		t.Errorf("Addr() = %q, Err() = %v, want the move to %q", addr, err, to)
	}
	wantServing(t, l)
}

func TestAMoveWindowsRefusesClosesLiveConnectionsAndHappens(t *testing.T) {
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

			wantMoved(t, l, to)
		})
	}
}

func TestAMoveWindowsRefusesResetsWhatItCloses(t *testing.T) {
	for name, open := range map[string]func(*testing.T, string) *bufio.Reader{"taken over": openLive, "answered": openIdle} {
		t.Run(name, func(t *testing.T) {
			l, from, to := exclusiveRig(t, "127.0.0.1", "0.0.0.0", wsaEADDRINUSE)
			_, port, _ := net.SplitHostPort(from)
			client := open(t, port)

			l.Move(to)

			// A graceful close reads as a plain end, which io.ReadAll reports as no error.
			if _, err := io.ReadAll(client); err == nil {
				t.Error("the connection was closed gracefully, want it reset")
			}
			wantMoved(t, l, to)
		})
	}
}

func TestAMoveWindowsRefusesSendsWhatWasWrittenBeforeItResets(t *testing.T) {
	l, from, to := exclusiveRig(t, "127.0.0.1", "0.0.0.0", wsaEADDRINUSE)
	_, port, _ := net.SplitHostPort(from)
	client := openLive(t, port)
	var server net.Conn
	l.mu.Lock()
	for c := range l.open {
		server = c
	}
	l.mu.Unlock()
	if _, err := io.WriteString(server, "move\n"); err != nil {
		t.Fatal(err)
	}
	clock := l.after
	graced := false
	l.after = func(d time.Duration) <-chan time.Time {
		if d != answerGrace {
			return clock(d)
		}
		graced = true
		if _, err := io.WriteString(server, "still open\n"); err != nil {
			t.Errorf("reset before the grace ended: %v", err)
		}
		for _, want := range []string{"\r\n", "move\n", "still open\n"} {
			if got, err := client.ReadString('\n'); got != want {
				t.Errorf("the client read %q, %v, want %q", got, err, want)
			}
		}
		return fired
	}

	l.Move(to)

	if !graced {
		t.Error("the connection got no grace")
	}
	if _, err := io.ReadAll(client); err == nil {
		t.Error("the connection was not reset after the grace")
	}
	wantMoved(t, l, to)
}

// waitingRig is a move from fromHost to toHost that stays refused until the test frees an address and ticks.
type waitingRig struct {
	l        *listener
	from, to string
	tick     chan<- time.Time
	mu       sync.Mutex
	free     string
	narrowed int
}

func startWaiting(t *testing.T, fromHost, toHost string) *waitingRig {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	r := &waitingRig{from: net.JoinHostPort(fromHost, port), to: net.JoinHostPort(toHost, port)}
	r.l = serveRig(t, ln, r.from)
	t.Cleanup(r.l.Stop)
	r.l.bind = func(addr string) (net.Listener, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if addr == r.free {
			return standIn()
		}
		return nil, bindRefused(addr, wsaEADDRINUSE)
	}
	r.l.narrowed = func() { r.narrowed++ }
	r.tick = handClock(r.l)

	r.l.Move(r.to)

	if err := r.l.Err(); err == nil || !strings.Contains(err.Error(), "Restart Admiral") {
		t.Fatalf("Err() = %v while still waiting, want word to restart Admiral", err)
	}
	return r
}

func (r *waitingRig) freeUp(addr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.free = addr
}

// end ticks until the wait is over and checks the server lived through it.
func (r *waitingRig) end(t *testing.T) {
	t.Helper()
	select {
	case r.tick <- time.Time{}:
	case <-r.l.waitDone: // a try already running found the address free
	}
	<-r.l.waitDone
	select {
	case err := <-r.l.fatal:
		t.Fatalf("the move ended the server: %v", err)
	default:
	}
}

func TestAMoveWindowsKeepsRefusingKeepsTheOldAddressAndTheServer(t *testing.T) {
	r := startWaiting(t, "127.0.0.1", "0.0.0.0")

	r.freeUp(r.from)
	r.end(t)

	if err := r.l.Err(); r.l.Addr() != r.from || err == nil || !strings.Contains(err.Error(), "Restart Admiral") {
		t.Errorf("Addr() = %q, Err() = %v, want %q and word to restart Admiral", r.l.Addr(), err, r.from)
	}
	wantServing(t, r.l)
}

func TestAMoveWindowsKeepsRefusingTakesTheNewAddressWhenItFreesFirst(t *testing.T) {
	r := startWaiting(t, "0.0.0.0", "127.0.0.1")

	r.freeUp(r.to)
	r.end(t)

	wantMoved(t, r.l, r.to)
	if r.narrowed != 1 {
		t.Errorf("narrowed ran %d times, want once", r.narrowed)
	}
}

func TestAMoveWindowsStillWaitingIsRetargetedToTheOldAddress(t *testing.T) {
	r := startWaiting(t, "127.0.0.1", "0.0.0.0")

	r.l.Move(r.from)
	r.freeUp(r.to)
	r.tick <- time.Time{}
	r.tick <- time.Time{} // received only once the try before it is over
	select {
	case <-r.l.waitDone:
		t.Fatal("the wait ended on the address the move no longer aims at")
	default:
	}
	r.freeUp(r.from)
	r.end(t)

	wantMoved(t, r.l, r.from)
}

func TestAMoveWindowsStillWaitingEndsAtShutdown(t *testing.T) {
	r := startWaiting(t, "127.0.0.1", "0.0.0.0")
	r.freeUp(r.to)

	r.l.Stop()

	select {
	case <-r.l.waitDone:
	default:
		t.Fatal("Stop returned with the wait still going")
	}
	if r.l.Addr() != r.from {
		t.Errorf("Addr() = %q after Stop, want no move", r.l.Addr())
	}
}

// The request that asked for the move is answered before its connection closes.
func TestAMoveWindowsRefusesAnswersTheRequestInFlightFirst(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	held := &heldListener{Listener: ln}
	entered, release := make(chan struct{}), make(chan struct{})
	l := newListener(held, ln.Addr().String(), false)
	l.hostIPs = func() []net.IP { return nil }
	l.serveWith(&http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(entered)
			<-release
		}
	})})
	t.Cleanup(func() { _ = l.srv.Close() })
	l.bind = held.bind(wsaEADDRINUSE)
	waiting, answered := make(chan struct{}), make(chan struct{})
	l.after = func(d time.Duration) <-chan time.Time {
		if d == answerBound { // never ends: only the answer does
			close(waiting)
			return nil
		}
		grace := make(chan time.Time)
		go func() {
			<-answered
			close(grace)
		}()
		return grace
	}
	l.start()

	status := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://127.0.0.1:" + port + "/slow")
		if err == nil {
			resp.Body.Close()
		}
		status <- err
		close(answered)
	}()
	<-entered
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		l.Move("0.0.0.0:" + port)
	}()
	<-waiting
	close(release)

	if err := <-status; err != nil {
		t.Errorf("the request in flight got no answer: %v", err)
	}
	<-moved
	if err := l.Err(); err != nil {
		t.Errorf("Err() = %v, want the move", err)
	}
}

// chanListener does its waiting on channels, which synctest can see, where a socket's Accept is invisible to it.
type chanListener struct {
	failed chan error
	closed chan struct{}
	once   sync.Once
}

func newChanListener() *chanListener {
	return &chanListener{failed: make(chan error), closed: make(chan struct{})}
}

func (c *chanListener) Accept() (net.Conn, error) {
	select {
	case err := <-c.failed:
		return nil, err
	case <-c.closed:
		return nil, net.ErrClosed
	}
}

func (c *chanListener) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *chanListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }

func TestAShutDownServerIsNotAFailedListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &http.Server{}
		l := newListener(newChanListener(), "127.0.0.1:1", false)
		l.serveWith(srv)
		l.start()
		synctest.Wait()
		if err := srv.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // the goroutine that serves has ended, so what it was going to report is there
		select {
		case err := <-l.fatal:
			t.Fatalf("a shut down server was reported as a failed listener: %v", err)
		default:
		}
	})
}

func TestAListenerThatFailsUnaskedIsFatal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := newChanListener()
		l := newListener(ln, "127.0.0.1:1", false)
		l.serveWith(&http.Server{})
		l.start()
		broken := errors.New("the socket broke")
		ln.failed <- broken
		synctest.Wait()
		select {
		case err := <-l.fatal:
			if !errors.Is(err, broken) {
				t.Fatalf("fatal = %v, want %v", err, broken)
			}
		default:
			t.Fatal("a failed listener was not reported")
		}
	})
}
