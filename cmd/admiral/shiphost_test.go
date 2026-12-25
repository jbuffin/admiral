// The server's choice of session host, on a pipe.
package main

import (
	"context"
	"net"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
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
