package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"
)

// Windows' two answers for a port that is taken, by number so every platform can test the rules.
const (
	wsaEACCES     = syscall.Errno(10013)
	wsaEADDRINUSE = syscall.Errno(10048)
)

const (
	rebindStep  = 100 * time.Millisecond
	rebindTries = 50
	answerBound = 5 * time.Second
	answerGrace = 500 * time.Millisecond // between a write and the reset that could discard it
	waitStep    = time.Second
)

// heldByWindows is a refusal Windows also gives for Admiral's own open connections, which hold the port there.
func heldByWindows(err error) bool {
	return errors.Is(err, wsaEADDRINUSE) || errors.Is(err, wsaEACCES)
}

func portTaken(err error) bool { return errors.Is(err, syscall.EADDRINUSE) || heldByWindows(err) }

// listener is Admiral's one TCP listener, which follows the Tailscale mode unless --listen fixed the address.
type listener struct {
	srv      *http.Server
	explicit bool
	fatal    chan error

	mu   sync.Mutex
	ln   net.Listener
	addr string
	err  error // why the last move failed, nil after a good one
	// attempted is the address the last move aimed at; it differs from addr after a failed bind.
	attempted string
	retired   map[net.Listener]bool
	conns     map[net.Conn]struct{}
	// open holds every accepted connection until it closes, hijacked ones included, each with its listener.
	open    map[*openConn]net.Listener
	busy    map[net.Conn]bool // answering a request
	idled   chan struct{}
	closing map[net.Listener]bool

	// waiting is a move still going after Move returned, with nothing listening; cause is why.
	waiting  bool
	cause    error
	waitDone chan struct{}
	stopped  bool
	quit     chan struct{}
	// narrowed is run after a move that leaves Admiral listening on loopback only.
	narrowed func()

	// bind, hostIPs and after are seams: tests answer them to stand in for another system and its clock.
	bind    func(addr string) (net.Listener, error)
	hostIPs func() []net.IP
	after   func(time.Duration) <-chan time.Time
}

// newListener is given its server later, once the routes that read it exist.
func newListener(ln net.Listener, addr string, explicit bool) *listener {
	return &listener{ln: ln, addr: addr, attempted: addr, explicit: explicit, fatal: make(chan error, 1),
		retired: map[net.Listener]bool{}, conns: map[net.Conn]struct{}{}, bind: listenTCP, hostIPs: nonLoopbackIPs,
		open: map[*openConn]net.Listener{}, busy: map[net.Conn]bool{}, idled: make(chan struct{}, 1),
		closing: map[net.Listener]bool{}, quit: make(chan struct{}), after: time.After}
}

func (l *listener) serveWith(srv *http.Server) {
	l.srv = srv
	srv.ConnState = l.track
}

func (l *listener) track(c net.Conn, s http.ConnState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch s {
	case http.StateNew:
		l.conns[c] = struct{}{}
	case http.StateClosed, http.StateHijacked:
		delete(l.conns, c)
	}
	if s == http.StateActive {
		l.busy[c] = true
		return
	}
	delete(l.busy, c)
	select {
	case l.idled <- struct{}{}:
	default:
	}
}

type trackedListener struct {
	net.Listener
	owner *listener
}

func (t trackedListener) Accept() (net.Conn, error) {
	c, err := t.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l := t.owner
	oc := &openConn{Conn: c, owner: l}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open[oc] = t.Listener
	if l.closing[t.Listener] { // accepted while the listener's connections were being closed
		_ = oc.SetLinger(0)
		_ = c.Close()
	}
	return oc, nil
}

type openConn struct {
	net.Conn
	owner *listener
}

func (c *openConn) Close() error {
	// Closed first, so whoever no longer finds it in open finds the port let go.
	err := c.Conn.Close()
	c.owner.mu.Lock()
	delete(c.owner.open, c)
	c.owner.mu.Unlock()
	return err
}

// SetLinger passes through to the socket: zero makes Close reset the connection.
func (c *openConn) SetLinger(sec int) error {
	if s, ok := c.Conn.(interface{ SetLinger(int) error }); ok {
		return s.SetLinger(sec)
	}
	return nil
}

// reset lets go of the port at once, where a graceful close leaves it to the client.
func (c *openConn) reset() {
	_ = c.SetLinger(0)
	_ = c.Close()
}

// CloseWrite keeps net/http's graceful close, which it finds by this method.
func (c *openConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return nil
}

// start serves the current listener; one that fails, neither retired nor shut down, is fatal.
func (l *listener) start() {
	l.mu.Lock()
	ln := l.ln
	l.mu.Unlock()
	l.serve(ln)
}

func (l *listener) serve(ln net.Listener) {
	go func() {
		err := l.srv.Serve(trackedListener{Listener: ln, owner: l})
		l.mu.Lock()
		gone := l.retired[ln]
		l.mu.Unlock()
		if !gone && !errors.Is(err, http.ErrServerClosed) {
			select {
			case l.fatal <- err:
			default:
			}
		}
	}()
}

func (l *listener) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.addr
}

// Err is why the last move failed, nil when it didn't.
func (l *listener) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Listening is whether the bound address answers other devices, and why the last move failed, read together.
func (l *listener) Listening() (lan bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	host, _, _ := net.SplitHostPort(l.addr)
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback(), l.err
}

// Attempted is the address the last move aimed at, which is the bound one unless that bind failed.
func (l *listener) Attempted() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.attempted
}

// Settle records that the address now wanted is the one already bound, which ends a failed move's error.
func (l *listener) Settle() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempted, l.err = l.addr, nil
}

// Move binds want and retires the old listener. A bind that fails keeps (or restores) the old one.
// Connections already accepted are left alone (see DropOffLoopback), except where Windows holds the port for them.
// There, a port that stays held is waited for after Move returns.
func (l *listener) Move(want string) {
	if l.Retarget(want) {
		return
	}
	l.mu.Lock()
	waited := l.waitDone
	l.mu.Unlock()
	if waited != nil {
		<-waited
	}
	l.mu.Lock()
	old, oldAddr := l.ln, l.addr
	l.attempted = want
	l.mu.Unlock()
	nl, err := l.bind(want)
	if err == nil {
		l.swap(nl, want, old)
		return
	}
	// Only a bind refused on the wanted port can be the old listener's doing (a wider address overlapping it on some
	// systems); a refusal elsewhere, such as the test build's LAN port, says nothing about it.
	retired := false
	var op *net.OpError
	if portTaken(err) && errors.As(err, &op) && op.Addr != nil && samePort(op.Addr.String(), want) && samePort(oldAddr, want) {
		// The wildcard overlaps loopback only here; if another address holds the port, the bind would fail after loopback went dark.
		if taken := l.heldElsewhere(want); taken != nil {
			err = taken
			log.Printf("admiral: could not listen on %s, keeping %s: %v", want, oldAddr, err)
			l.mu.Lock()
			l.err = fmt.Errorf("could not listen on %s: %w", want, err)
			l.mu.Unlock()
			return
		}
		if heldByWindows(err) {
			l.awaitAnswers()
			l.retire(old)
			if nl, err = l.rebindClosed(old, want); err != nil {
				l.waitFor(err)
				return
			}
			l.swap(nl, want, nil)
			return
		}
		l.retire(old)
		retired = true
		if nl, err = l.bind(want); err == nil {
			l.swap(nl, want, nil)
			return
		}
	}
	log.Printf("admiral: could not listen on %s, keeping %s: %v", want, oldAddr, err)
	if retired && !l.restore(oldAddr) {
		return
	}
	// Only now: a reader that sees the failure finds the old listener answering again.
	l.mu.Lock()
	l.err = fmt.Errorf("could not listen on %s: %w", want, err)
	l.mu.Unlock()
}

// awaitAnswers lets the requests being answered finish, the one that asked for the move among them.
func (l *listener) awaitAnswers() {
	deadline := l.after(answerBound)
	for l.answering() {
		select {
		case <-l.idled:
		case <-deadline:
			return
		case <-l.quit:
			return
		}
	}
}

// pause waits d, and is false when Admiral is shutting down instead.
func (l *listener) pause(d time.Duration) bool {
	select {
	case <-l.after(d):
		return true
	case <-l.quit:
		return false
	}
}

// rebindClosed resets every connection of the retired listener and binds want. The grace first lets what was just
// written, an answer or the move message to a WebSocket, reach its client.
func (l *listener) rebindClosed(old net.Listener, want string) (net.Listener, error) {
	l.mu.Lock()
	l.closing[old] = true
	var drop []*openConn
	for c, from := range l.open {
		if from == old {
			drop = append(drop, c)
		}
	}
	l.mu.Unlock()
	if len(drop) > 0 {
		l.pause(answerGrace)
		for _, c := range drop {
			c.reset()
		}
	}
	nl, err := l.bind(want)
	for i := 1; i < rebindTries && heldByWindows(err) && l.pause(rebindStep); i++ {
		nl, err = l.bind(want)
	}
	return nl, err
}

// waitFor listens on whichever of the wanted and the old address binds first, however long that takes, because a
// server with no listener beats one that ended. The tries after the first don't hold up the caller.
func (l *listener) waitFor(cause error) {
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		return
	}
	done := make(chan struct{})
	l.waiting, l.cause, l.waitDone = true, cause, done
	l.mu.Unlock()
	if l.bindEither() {
		close(done)
		return
	}
	l.mu.Lock()
	l.err = toRestart(l.attempted, cause)
	log.Printf("admiral: not listening, still trying %s and %s; restart Admiral if this lasts: %v", l.attempted, l.addr, cause)
	l.mu.Unlock()
	go func() {
		defer close(done)
		for l.pause(waitStep) && !l.bindEither() {
		}
	}()
}

func toRestart(want string, cause error) error {
	return fmt.Errorf("could not listen on %s: %w. Restart Admiral to listen there", want, cause)
}

// bindEither is one try of a waiting move; it is true when there is nothing left to wait for.
func (l *listener) bindEither() bool {
	l.mu.Lock()
	want, kept, stopped := l.attempted, l.addr, l.stopped
	l.mu.Unlock()
	if stopped {
		return true
	}
	addrs := []string{want}
	if kept != want {
		addrs = append(addrs, kept)
	}
	for _, addr := range addrs {
		if nl, err := l.bind(addr); err == nil && l.takeBack(nl, addr) {
			return true
		}
	}
	return false
}

// takeBack ends a wait on nl, unless the move was retargeted away from addr while it was being bound.
func (l *listener) takeBack(nl net.Listener, addr string) bool {
	l.mu.Lock()
	if l.stopped || (addr != l.attempted && addr != l.addr) {
		l.mu.Unlock()
		_ = nl.Close()
		return false
	}
	l.ln, l.addr, l.waiting, l.err = nl, addr, false, nil
	moved := addr == l.attempted
	if !moved {
		l.err = toRestart(l.attempted, l.cause)
		log.Printf("admiral: keeping %s: %v", addr, l.err)
	}
	l.mu.Unlock()
	l.serve(nl)
	if moved {
		l.arrived(addr)
	}
	return true
}

// Retarget points a move that is still waiting at want, and is false when none is.
func (l *listener) Retarget(want string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.waiting {
		return false
	}
	l.attempted, l.err = want, nil
	if want != l.addr {
		l.err = toRestart(want, l.cause)
	}
	return true
}

// Stop ends a waiting move and keeps any other from starting.
func (l *listener) Stop() {
	l.mu.Lock()
	if !l.stopped {
		l.stopped = true
		close(l.quit)
	}
	done := l.waitDone
	l.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (l *listener) arrived(addr string) {
	host, _, _ := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); l.narrowed != nil && ip != nil && ip.IsLoopback() {
		l.narrowed()
	}
}

func (l *listener) answering() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.busy) > 0
}

// samePort is whether two listen addresses name one port, the only way the old listener can be what blocks a bind.
func samePort(a, b string) bool {
	_, pa, erra := net.SplitHostPort(a)
	_, pb, errb := net.SplitHostPort(b)
	return erra == nil && errb == nil && pa == pb
}

// restore binds the retired address once more; if that fails too, Admiral has no listener and ends.
func (l *listener) restore(addr string) bool {
	restored, err := l.bind(addr)
	if err != nil {
		select {
		case l.fatal <- fmt.Errorf("could not listen on %s again: %w", addr, err):
		default:
		}
		return false
	}
	l.mu.Lock()
	l.ln = restored
	l.mu.Unlock()
	l.start()
	return true
}

func (l *listener) retire(ln net.Listener) {
	l.mu.Lock()
	l.retired[ln] = true
	l.mu.Unlock()
	_ = ln.Close()
}

func (l *listener) swap(nl net.Listener, addr string, old net.Listener) {
	l.mu.Lock()
	l.ln, l.addr, l.attempted, l.err = nl, addr, addr, nil
	l.mu.Unlock()
	if old != nil {
		l.retire(old)
	}
	l.serve(nl)
	l.arrived(addr)
}

// DropOffLoopback closes the connections that came in on an address other than loopback, which the listener no longer serves.
func (l *listener) DropOffLoopback() {
	l.mu.Lock()
	var drop []net.Conn
	for c := range l.conns {
		if a, ok := c.LocalAddr().(*net.TCPAddr); ok && !a.IP.IsLoopback() {
			drop = append(drop, c)
		}
	}
	l.mu.Unlock()
	for _, c := range drop {
		_ = c.Close()
	}
}

// nonLoopbackIPs is every address of this computer's up interfaces that is not loopback.
func nonLoopbackIPs() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			ips = append(ips, n.IP)
		}
	}
	return ips
}

// heldElsewhere binds the wanted port on each non-loopback address of this computer, which a wildcard bind needs free
// too, and returns the first refusal. It holds nothing afterward.
func (l *listener) heldElsewhere(want string) error {
	host, port, err := net.SplitHostPort(want)
	if err != nil || (host != "" && !net.ParseIP(host).IsUnspecified()) {
		return nil
	}
	for _, ip := range l.hostIPs() {
		probe, err := l.bind(net.JoinHostPort(ip.String(), port))
		if err != nil {
			if portTaken(err) {
				return err
			}
			continue
		}
		_ = probe.Close()
	}
	return nil
}
