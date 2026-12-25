// Package hosttest is a session host in memory that runs only once something starts it, for tests on any platform.
package hosttest

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Host stands in for the pipe a session host listens on.
type Host struct {
	mu     sync.Mutex
	host   *conptyhost.Host
	starts int
	wg     sync.WaitGroup
}

// New is a pipe with no host on it; the test's end stops whatever was started.
func New(t testing.TB) *Host {
	h := &Host{}
	// A test's folders share one cleanup, registered by the first: made here, they are removed after the programs end, as Windows needs.
	t.TempDir()
	t.Cleanup(func() {
		h.Exit()
		h.wg.Wait()
	})
	return h
}

// Dial connects to the running host, or says there is none.
func (h *Host) Dial(context.Context) (net.Conn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.host == nil {
		return nil, sessionhost.ErrNoHost
	}
	client, server := net.Pipe()
	host := h.host
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		host.ServeConn(context.Background(), server)
	}()
	return client, nil
}

// Start runs a host if none is running, and dials it.
func (h *Host) Start(ctx context.Context) (net.Conn, error) {
	h.mu.Lock()
	if h.host == nil {
		h.host = conptyhost.NewPlain("test")
		h.starts++
	}
	h.mu.Unlock()
	return h.Dial(ctx)
}

// Exit ends the host and its programs, as a crash would.
func (h *Host) Exit() {
	h.mu.Lock()
	host := h.host
	h.host = nil
	h.mu.Unlock()
	if host != nil {
		host.Close()
	}
}

// Starts counts the hosts started.
func (h *Host) Starts() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.starts
}

// Server is a server's session host over this pipe, watching until the test ends.
func (h *Host) Server(t testing.TB) sessionhost.SessionHost {
	t.Helper()
	server, err := sessionhost.NewPipeHost(h.Dial, "test", sessionhost.StartsHost(h.Start))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return server
}
