// Package hosttest is a session host in memory that runs only once something starts it, for tests on any platform.
package hosttest

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// Host stands in for the pipe a session host listens on.
type Host struct {
	mu     sync.Mutex
	host   *conptyhost.Host
	starts int
	wg     sync.WaitGroup
	dieOn  string
	fail   error
	// old is the version of a host too old to use that serves the pipe, "" for none.
	old string
	// closing is a host that gave up its pipe and has not exited.
	closing bool
	refused chan struct{}
}

// New is a pipe with no host on it; the test's end stops whatever was started.
func New(t testing.TB) *Host {
	h := &Host{refused: make(chan struct{}, 1)}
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
	if h.fail != nil {
		return nil, h.fail
	}
	if h.closing {
		return nil, sessionhost.ErrHostClosing
	}
	if h.old != "" {
		return h.dialOld(h.old), nil
	}
	if h.host == nil {
		return nil, sessionhost.ErrNoHost
	}
	client, server := net.Pipe()
	host := h.host
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		host.ServeConn(context.Background(), dyingConn{server, h})
	}()
	return client, nil
}

// dialOld answers the hello as a host of protocol 0 would; the caller holds mu.
func (h *Host) dialOld(version string) net.Conn {
	client, server := net.Pipe()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer server.Close()
		if _, err := pipeproto.ReadMessage(server); err != nil {
			return
		}
		body, err := json.Marshal(map[string]any{"op": pipeproto.OpHello, "protocol": 0, "version": version})
		if err == nil {
			_ = pipeproto.WriteFrame(server, pipeproto.KindJSON, body)
		}
	}()
	return client
}

// Outdate ends any host and puts one too old to use, of this version, on the pipe.
func (h *Host) Outdate(version string) {
	h.Exit()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.old = version
}

// Update ends the outdated host and leaves a usable one serving the pipe.
func (h *Host) Update() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.old = ""
	h.host = conptyhost.NewPlain("test")
}

// FailDials makes every dial fail with err, or none with nil.
func (h *Host) FailDials(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fail = err
}

// DieOn ends the host, cutting the connection, when one next sends op.
func (h *Host) DieOn(op string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dieOn = op
}

type dyingConn struct {
	net.Conn
	h *Host
}

func (c dyingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.h.dies(b[:n]) {
		_ = c.Conn.Close()
		return 0, net.ErrClosed
	}
	return n, err
}

func (h *Host) dies(sent []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dieOn == "" || !bytes.Contains(sent, []byte(`"`+h.dieOn+`"`)) {
		return false
	}
	h.dieOn = ""
	host := h.host
	h.host = nil
	if host != nil {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			host.Close()
		}()
	}
	return true
}

// Start runs a host if none is running, and dials it.
func (h *Host) Start(ctx context.Context) (net.Conn, error) {
	h.mu.Lock()
	if h.closing {
		select {
		case h.refused <- struct{}{}:
		default:
		}
	}
	if h.host == nil && h.old == "" && !h.closing {
		h.host = conptyhost.NewPlain("test")
		h.starts++
	}
	h.mu.Unlock()
	return h.Dial(ctx)
}

// Closing is a host told to stop: it takes no connection and ends its programs, and has not exited until Exit.
func (h *Host) Closing() {
	h.mu.Lock()
	host := h.host
	h.host, h.closing = nil, true
	h.mu.Unlock()
	if host != nil {
		host.Close()
	}
}

// Refused is sent on when a start is turned away by a closing host.
func (h *Host) Refused() <-chan struct{} { return h.refused }

// Exit ends the host and its programs, as a crash would.
func (h *Host) Exit() {
	h.mu.Lock()
	host := h.host
	h.host, h.closing = nil, false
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
func (h *Host) Server(t testing.TB, opts ...sessionhost.PipeHostOption) sessionhost.SessionHost {
	t.Helper()
	server, err := sessionhost.NewPipeHost(h.Dial, "test", append(opts, sessionhost.StartsHost(h.Start))...)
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
