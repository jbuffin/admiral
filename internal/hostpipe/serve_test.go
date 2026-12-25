package hostpipe

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

type listener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
	failed chan error
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case err := <-l.failed:
		return nil, err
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
	return servingAfter(t, ctx, nil)
}

func servingAfter(t *testing.T, ctx context.Context, after func(time.Duration) <-chan time.Time) (*listener, <-chan error) {
	t.Helper()
	l := &listener{conns: make(chan net.Conn), closed: make(chan struct{}), failed: make(chan error)}
	h := conptyhost.New("v")
	done := make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		done <- Serve(ctx, l, h, after)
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

func TestServeReportsAListenerClosedUnderIt(t *testing.T) {
	l, done := serving(t, t.Context())
	_ = l.Close()
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Errorf("Serve = %v, want the listener's error", err)
	}
}

func TestAFailedAcceptEndsNothing(t *testing.T) {
	paused, resume := make(chan struct{}), make(chan time.Time)
	l, done := servingAfter(t, t.Context(), func(time.Duration) <-chan time.Time {
		paused <- struct{}{}
		return resume
	})
	l.failed <- errors.New("out of resources")
	select {
	case <-paused:
	case err := <-done:
		t.Fatalf("Serve = %v after one failed accept", err)
	}
	resume <- time.Time{}
	if err := sessionhost.ShutdownHost(t.Context(), l.dial(t), "v", true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("Serve = %v", err)
	}
}
