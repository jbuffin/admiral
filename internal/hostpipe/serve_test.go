package hostpipe

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

type listener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *listener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *listener) Addr() net.Addr { return nil }

func serving(t *testing.T, ctx context.Context) (*listener, <-chan error) {
	t.Helper()
	l := &listener{conns: make(chan net.Conn), closed: make(chan struct{})}
	h := conptyhost.New("v")
	done := make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		done <- Serve(ctx, l, h)
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-ended
	})
	return l, done
}

func (l *listener) dial(t *testing.T) net.Conn {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	l.conns <- server
	return client
}

func TestServeEndsAndStopsListeningOnceToldToShutDown(t *testing.T) {
	l, done := serving(t, t.Context())
	if err := sessionhost.ShutdownHost(t.Context(), l.dial(t), "v", true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("Serve = %v", err)
	}
	<-l.closed
}

func TestServeEndsWhenItsContextDoes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	_, done := serving(t, ctx)
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

func TestServeReportsAListenerThatFails(t *testing.T) {
	l, done := serving(t, t.Context())
	_ = l.Close()
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Errorf("Serve = %v, want the listener's error", err)
	}
}
