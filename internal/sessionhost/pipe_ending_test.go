// What a caller gets while its connection to a host that exited is not yet given up.
package sessionhost_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// heldConn keeps its client from finishing with a hang-up until released, so the dead client stays in use.
type heldConn struct {
	net.Conn
	released <-chan struct{}
}

func (c heldConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil {
		<-c.released
	}
	return n, err
}

func (c heldConn) Close() error {
	<-c.released
	return c.Conn.Close()
}

// exitedUnnoticed is a server whose watched host has exited unnoticed; starting a host lets it notice.
func exitedUnnoticed(t *testing.T) (*hosttest.Host, sessionhost.SessionHost) {
	t.Helper()
	pipe := hosttest.New(t)
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	var first sync.Once
	dial := func(ctx context.Context) (net.Conn, error) {
		conn, err := pipe.Dial(ctx)
		if err == nil {
			first.Do(func() { conn = heldConn{conn, released} })
		}
		return conn, err
	}
	start := func(ctx context.Context) (net.Conn, error) {
		release()
		return pipe.Start(ctx)
	}
	host, err := pipe.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = host.Close()
	h, err := sessionhost.NewPipeHost(dial, "test", sessionhost.StartsHost(start))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	t.Cleanup(func() { release(); cancel(); <-done })
	ready(t, h)
	pipe.Exit()
	return pipe, h
}

func TestPipeReadOnAHostThatExitedSaysThereIsNone(t *testing.T) {
	_, h := exitedUnnoticed(t)
	_, err := h.ReadOption(t.Context(), sessionhost.SessionTarget("chat"), "fleet")
	if !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("ReadOption = %v, want no host", err)
	}
}

func TestPipeDoesNotRepeatAReadOfAPane(t *testing.T) {
	_, h := exitedUnnoticed(t)
	_, err := h.ReadOption(t.Context(), sessionhost.PaneTarget("%1"), "fleet")
	// The next host numbers its panes afresh, so its %1 is another ship's.
	if !errors.Is(err, sessionhost.ErrHostUnavailable) || errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("ReadOption = %v, want the lost connection's error", err)
	}
}

func TestPipeEnsureFleetReplacesAHostThatExited(t *testing.T) {
	pipe, h := exitedUnnoticed(t)
	if err := h.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatalf("EnsureFleet: %v", err)
	}
	if n := pipe.Starts(); n != 2 {
		t.Errorf("%d hosts started, want 2", n)
	}
}

func TestPipeDoesNotRepeatAStartTheConnectionEndedUnder(t *testing.T) {
	_, h := exitedUnnoticed(t)
	_, err := h.StartSession(t.Context(), sessionhost.SessionSpec{Name: "one"})
	// A second send would find the pipe empty and say so.
	if !errors.Is(err, sessionhost.ErrHostUnavailable) || errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("StartSession = %v, want the lost connection's error", err)
	}
}
