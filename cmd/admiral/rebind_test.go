package main

import (
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"
)

// linuxBinds answers like Linux: a wildcard bind fails while anything holds the port, loopback included, and a
// non-loopback address fails while lanTaken is set.
type linuxBinds struct {
	lanTaken bool
	lan      net.IP
}

func (b *linuxBinds) bind(addr string) (net.Listener, error) {
	host, port, _ := net.SplitHostPort(addr)
	busy := &net.OpError{Op: "listen", Net: "tcp", Addr: &net.TCPAddr{Port: 0}, Err: syscall.EADDRINUSE}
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
