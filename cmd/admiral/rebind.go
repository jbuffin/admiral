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
		closing: map[net.Listener]bool{}, after: time.After}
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

// CloseWrite keeps net/http's graceful close, which it finds by this method.
func (c *openConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return nil
}

// start serves the current listener; a listener that fails without having been retired is fatal.
func (l *listener) start() {
	l.mu.Lock()
	ln := l.ln
	l.mu.Unlock()
	go func() {
		err := l.srv.Serve(trackedListener{Listener: ln, owner: l})
		l.mu.Lock()
		gone := l.retired[ln]
		l.mu.Unlock()
		if !gone {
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
func (l *listener) Move(want string) {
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
		windows := heldByWindows(err)
		l.retire(old)
		retired = true
		if windows {
			nl, err = l.rebindClosed(old, want)
		} else {
			nl, err = l.bind(want)
		}
		if err == nil {
			l.swap(nl, want, nil)
			return
		}
	}
	log.Printf("admiral: could not listen on %s, keeping %s: %v", want, oldAddr, err)
	if retired && !l.restore(oldAddr) {
		return
	}
	// Only now: a reader that sees the failure finds the old listener answering again.
	failed := fmt.Errorf("could not listen on %s: %w", want, err)
	if retired && heldByWindows(err) {
		failed = fmt.Errorf("could not listen on %s: %w. Restart Admiral to listen there", want, err)
	}
	l.mu.Lock()
	l.err = failed
	l.mu.Unlock()
}

// rebindClosed lets the requests being answered finish, closes every connection of the retired listener, and binds want.
func (l *listener) rebindClosed(old net.Listener, want string) (net.Listener, error) {
	deadline := l.after(answerBound)
wait:
	for l.answering() {
		select {
		case <-l.idled:
		case <-deadline:
			break wait
		}
	}
	l.mu.Lock()
	l.closing[old] = true
	var drop []*openConn
	for c, from := range l.open {
		if from == old {
			drop = append(drop, c)
		}
	}
	l.mu.Unlock()
	for _, c := range drop {
		_ = c.Close()
	}
	nl, err := l.bind(want)
	for i := 1; i < rebindTries && heldByWindows(err); i++ {
		<-l.after(rebindStep)
		nl, err = l.bind(want)
	}
	return nl, err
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

// restore binds the retired address once more; if that fails too, Admiral has no listener and ends. A port Windows
// still holds is waited for instead.
func (l *listener) restore(addr string) bool {
	restored, err := l.bind(addr)
	if heldByWindows(err) {
		log.Printf("admiral: %s is still held, waiting to listen on it again: %v", addr, err)
	}
	for heldByWindows(err) {
		<-l.after(rebindStep)
		restored, err = l.bind(addr)
	}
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
	l.start()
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
