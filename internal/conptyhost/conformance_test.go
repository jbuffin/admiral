// The session host conformance suite's Model tiers, through the pipe client, against the host core on plain pipes.
package conptyhost_test

import (
	"bytes"
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

// deadline is the one clock of a test: every wait ends by it.
const deadline = 30 * time.Second

// serving is a host core behind in-memory connections, replaceable as a restarted host is.
type serving struct {
	new func(version string) *conptyhost.Host
	// link makes one connection's two ends; nil is net.Pipe.
	link  func() (client, server net.Conn, err error)
	mu    sync.Mutex
	host  *conptyhost.Host
	conns []net.Conn
	wg    sync.WaitGroup
}

func newServing(t *testing.T) *serving {
	t.Helper()
	return newServingOf(t, conptyhost.NewPlain)
}

// newServingOf is newServing with the constructor of the hosts it serves.
func newServingOf(t *testing.T, newHost func(version string) *conptyhost.Host) *serving {
	t.Helper()
	// Made first so it is removed last, after the host has ended the programs that sit in it.
	t.TempDir()
	s := &serving{new: newHost, host: newHost("host-version")}
	t.Cleanup(func() {
		s.drop()
		s.mu.Lock()
		host := s.host
		s.mu.Unlock()
		host.Close()
		s.wg.Wait()
	})
	return s
}

func (s *serving) dial(context.Context) (net.Conn, error) {
	client, server, err := s.ends()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	host := s.host
	w := &watched{Conn: server}
	s.conns = append(s.conns, w)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		host.ServeConn(context.Background(), w)
	}()
	return client, nil
}

func (s *serving) ends() (client, server net.Conn, err error) {
	if s.link != nil {
		return s.link()
	}
	client, server = net.Pipe()
	return client, server, nil
}

// watched notes whether a connection asked to join a pane.
type watched struct {
	net.Conn
	joined atomic.Bool
}

func (w *watched) Read(b []byte) (int, error) {
	n, err := w.Conn.Read(b)
	if bytes.Contains(b[:n], []byte(`"op":"join"`)) {
		w.joined.Store(true)
	}
	return n, err
}

// dropJoins cuts the connections that joined a pane and leaves the rest.
func (s *serving) dropJoins() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		if w := c.(*watched); w.joined.Load() {
			_ = w.Close()
		}
	}
}

// drop cuts every connection and leaves the host running.
func (s *serving) drop() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// crash puts a new host in place before the old one goes, so the next dial finds it.
func (s *serving) crash() {
	s.mu.Lock()
	old := s.host
	s.host = s.new("host-version")
	s.mu.Unlock()
	s.drop()
	old.Close()
}

func client(t *testing.T, dial func(context.Context) (net.Conn, error)) sessionhost.SessionHost {
	t.Helper()
	h, err := sessionhost.NewPipeHost(dial, "1.2.3")
	if err != nil {
		t.Fatalf("NewPipeHost: %v", err)
	}
	return h
}

func TestConformance(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		s := newServing(t)
		return conformance.Subject{
			Host:  client(t, s.dial),
			Crash: s.crash,
			// The host hands out ids, so one it has not reached is a live one made longer.
			Missing:     func(live sessionhost.PaneID) sessionhost.PaneID { return live + "999999" },
			NoTerminal:  "plain pipes are no terminal",
			DropViewers: func(*testing.T, sessionhost.PaneID) { s.dropJoins() },
		}
	})
}
