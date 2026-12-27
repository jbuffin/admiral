// The server's choice of session host, on a pipe.
package main

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/testexe"
)

// pipeStandIn is the server's client over a pipe in memory, noting when the old host was retired.
type pipeStandIn struct {
	*hosttest.Host
	retired chan struct{}
}

func (p pipeStandIn) DialOrStart(ctx context.Context) (net.Conn, error) { return p.Start(ctx) }

func (p pipeStandIn) Retire(context.Context) error {
	close(p.retired)
	return nil
}

func TestTheServerOnASessionHostRetiresTheOldOneAndStartsNoneUntilAsked(t *testing.T) {
	client := pipeStandIn{hosttest.New(t), make(chan struct{})}
	h, err := pipeShipHost(client, version)
	if err != nil {
		t.Fatal(err)
	}
	if !h.available() || h.socket != pipeproto.Socket {
		t.Errorf("available %v on socket %q, want ships on the session host's", h.available(), h.socket)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.run(ctx) }()
	defer func() { cancel(); <-done }()

	<-client.retired
	select {
	case <-h.sessions.Ready():
	case <-t.Context().Done():
		t.Fatal("never read an absent host")
	}
	if client.Starts() != 0 {
		t.Errorf("watching started %d hosts", client.Starts())
	}
	if err := h.sessions.EnsureFleet(ctx, ""); err != nil || client.Starts() != 1 {
		t.Errorf("EnsureFleet = %v, %d hosts", err, client.Starts())
	}
}

func (p pipeStandIn) Restart(context.Context) error { return nil }

// slowRetire is a client whose old host ends only when the test lets its Retire go.
type slowRetire struct {
	*hosttest.Host
	entered, release, dialed chan struct{}
	once                     *sync.Once
}

func (c slowRetire) DialOrStart(ctx context.Context) (net.Conn, error) {
	c.once.Do(func() { close(c.dialed) })
	return c.Start(ctx)
}

func (c slowRetire) Restart(context.Context) error { return nil }

func (c slowRetire) Retire(context.Context) error {
	close(c.entered)
	<-c.release
	c.Exit()
	return nil
}

// askedContext tells when its holder starts to wait on it.
type askedContext struct {
	context.Context
	asked chan struct{}
	once  *sync.Once
}

func (c askedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

func TestSetupStartedWhileTheOldHostIsRetiredWorksTheFirstTime(t *testing.T) {
	client := slowRetire{hosttest.New(t), make(chan struct{}), make(chan struct{}), make(chan struct{}), &sync.Once{}}
	old, err := client.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	h, err := pipeShipHost(client, version)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.run(ctx) }()
	defer func() { cancel(); <-done }()
	<-client.entered

	asked := askedContext{t.Context(), make(chan struct{}), &sync.Once{}}
	started := make(chan error, 1)
	go func() {
		started <- sessionhost.StartSetup(asked, h.sessions, nil, []string{testexe.Idle(t)})
	}()
	select {
	case <-client.dialed:
	case <-asked.asked:
	}
	close(client.release)
	if err := <-started; err != nil {
		t.Fatalf("StartSetup = %v", err)
	}
	if client.Starts() != 2 {
		t.Errorf("%d hosts, want the old one and a new one", client.Starts())
	}
}
