// The session host conformance suite's Model tiers, through the pipe client, against the host core on plain pipes.
package conptyhost_test

import (
	"context"
	"net"
	"sync"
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
	mu    sync.Mutex
	host  *conptyhost.Host
	conns []net.Conn
	wg    sync.WaitGroup
}

func newServing(t *testing.T) *serving {
	t.Helper()
	// Made first so it is removed last, after the host has ended the programs that sit in it.
	t.TempDir()
	s := &serving{host: conptyhost.NewPlain("host-version")}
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
	client, server := net.Pipe()
	s.mu.Lock()
	defer s.mu.Unlock()
	host := s.host
	s.conns = append(s.conns, server)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		host.ServeConn(context.Background(), server)
	}()
	return client, nil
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
	s.host = conptyhost.NewPlain("host-version")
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

func TestConformanceModel(t *testing.T) {
	conformance.RunModelPrograms(t, func(t *testing.T) conformance.Subject {
		s := newServing(t)
		return conformance.Subject{
			Host:  client(t, s.dial),
			Crash: s.crash,
			// The host hands out ids, so one it has not reached is a live one made longer.
			Missing:   func(live sessionhost.PaneID) sessionhost.PaneID { return live + "999999" },
			NoProgram: "plain pipes have no screen to capture",
		}
	})
}
