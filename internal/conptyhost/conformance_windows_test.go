// Every tier of the session host conformance suite over the named pipe, on plain pipes and on pseudoconsoles.
package conptyhost_test

import (
	"net"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

// overNamedPipe has s answer on a real pipe in place of net.Pipe.
func overNamedPipe(t *testing.T, s *serving) {
	t.Helper()
	dir := t.TempDir()
	l, err := hostpipe.Listen(dir)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	accepted, quit, ended := make(chan net.Conn), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			select {
			case accepted <- c:
			case <-quit:
				_ = c.Close()
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(quit)
		_ = l.Close()
		<-ended
	})
	s.link = func() (net.Conn, net.Conn, error) {
		client, err := hostpipe.Dial(t.Context(), dir)
		if err != nil {
			return nil, nil, err
		}
		select {
		case server := <-accepted:
			return client, server, nil
		case <-ended:
			_ = client.Close()
			return nil, nil, net.ErrClosed
		}
	}
}

func TestConformanceOverTheNamedPipe(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		s := newServing(t)
		overNamedPipe(t, s)
		return conformance.Subject{
			Host:        client(t, s.dial),
			Crash:       s.crash,
			Missing:     func(live sessionhost.PaneID) sessionhost.PaneID { return live + "999999" },
			NoTerminal:  "plain pipes are no terminal",
			DropViewers: func(*testing.T, sessionhost.PaneID) { s.dropJoins() },
		}
	})
}

func TestConformanceOnConPTY(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		s := newServingOf(t, conptyhost.NewConPTY)
		overNamedPipe(t, s)
		return conformance.Subject{
			Host:        client(t, s.dial),
			Crash:       s.crash,
			Missing:     func(live sessionhost.PaneID) sessionhost.PaneID { return live + "999999" },
			DropViewers: func(*testing.T, sessionhost.PaneID) { s.dropJoins() },
		}
	})
}
