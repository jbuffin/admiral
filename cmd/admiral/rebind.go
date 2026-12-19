package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"syscall"
)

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

	// bind and hostIPs are seams: tests answer them to stand in for a system whose wildcard bind overlaps loopback.
	bind    func(addr string) (net.Listener, error)
	hostIPs func() []net.IP
}

// newListener is given its server later, once the routes that read it exist.
func newListener(ln net.Listener, addr string, explicit bool) *listener {
	return &listener{ln: ln, addr: addr, attempted: addr, explicit: explicit, fatal: make(chan error, 1),
		retired: map[net.Listener]bool{}, conns: map[net.Conn]struct{}{}, bind: listenTCP, hostIPs: nonLoopbackIPs}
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
}

// start serves the current listener; a listener that fails without having been retired is fatal.
func (l *listener) start() {
	l.mu.Lock()
	ln := l.ln
	l.mu.Unlock()
	go func() {
		err := l.srv.Serve(ln)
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
// Connections already accepted are left alone; see DropOffLoopback.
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
	if errors.Is(err, syscall.EADDRINUSE) && errors.As(err, &op) && op.Addr != nil && samePort(op.Addr.String(), want) && samePort(oldAddr, want) {
		// The wildcard overlaps loopback only here; if another address holds the port, the bind would fail after loopback went dark.
		if taken := l.heldElsewhere(want); taken != nil {
			err = taken
			log.Printf("admiral: could not listen on %s, keeping %s: %v", want, oldAddr, err)
			l.mu.Lock()
			l.err = fmt.Errorf("could not listen on %s: %w", want, err)
			l.mu.Unlock()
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
			if errors.Is(err, syscall.EADDRINUSE) {
				return err
			}
			continue
		}
		_ = probe.Close()
	}
	return nil
}
