// What Windows' own sockets do with Admiral's listener.
package main

import (
	"net"
	"testing"
	"time"
)

// realRig serves Admiral's own listener on host and returns both addresses a move goes between.
func realRig(t *testing.T, fromHost, toHost string) (l *listener, from, to string) {
	t.Helper()
	ln, err := listenTCP(net.JoinHostPort(fromHost, "0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	from, to = net.JoinHostPort(fromHost, port), net.JoinHostPort(toHost, port)
	l = serveRig(t, ln, from)
	l.hostIPs = nonLoopbackIPs
	l.after = func(d time.Duration) <-chan time.Time {
		if d == answerGrace {
			return fired
		}
		return time.After(d) // the system gives no sign when a port frees
	}
	return l, from, to
}

func TestAWildcardListenerCannotBeShadowedOnLoopback(t *testing.T) {
	ln, err := listenTCP("0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if other, err := net.Listen("tcp", "127.0.0.1:"+port); err == nil {
		other.Close()
		t.Errorf("another socket took loopback on port %s, which Admiral's wildcard listener holds", port)
	}
}

func TestAnIdleListenerMovesToTheLANAndBackOnWindows(t *testing.T) {
	l, loopback, wildcard := realRig(t, "127.0.0.1", "0.0.0.0")
	for _, to := range []string{wildcard, loopback} {
		l.Move(to)
		if err := l.Err(); err != nil || l.Addr() != to {
			t.Fatalf("Addr() = %q, Err() = %v, want the move to %q", l.Addr(), err, to)
		}
	}
	wantServed(t, loopback)
}

func TestAMoveOverALiveConnectionHappensOnWindows(t *testing.T) {
	for name, c := range map[string]struct{ from, to string }{
		"loopback to wildcard": {"127.0.0.1", "0.0.0.0"},
		"wildcard to loopback": {"0.0.0.0", "127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			l, from, to := realRig(t, c.from, c.to)
			_, port, _ := net.SplitHostPort(from)
			openLive(t, port)

			l.Move(to)

			wantMoved(t, l, to)
		})
	}
}

func TestAMoveOverAnAnsweredSilentConnectionHappensOnWindows(t *testing.T) {
	l, from, to := realRig(t, "127.0.0.1", "0.0.0.0")
	_, port, _ := net.SplitHostPort(from)
	openIdle(t, port)

	l.Move(to)

	wantMoved(t, l, to)
}
