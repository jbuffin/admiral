package conversation_test

// A listener Admiral can't judge: the client reads the session and never answers it.

import (
	"context"
	"net/netip"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/proctree"
)

func TestAConnectionNobodyCanJudgeIsReadAndNeverAnswered(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = conversation.ObserveUIServerChecked(ctx, p.port(), wireSession, r,
			func(netip.AddrPort) proctree.Owner { return proctree.OwnerUnknown })
	}()
	p.handshake()
	p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
	p.recorded(colorAsked)
	p.settle(r)

	o := outcome(t, answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"})))
	if o.Status != conversation.CannotAnswer || o.Reason == "" {
		t.Errorf("outcome = %+v, want cannot, with a reason", o)
	}
	p.detached(cancel)
}

func TestTheOwnershipCheckGetsTheConnectionsOwnAddress(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	checked := make(chan netip.AddrPort, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = conversation.ObserveUIServerChecked(ctx, p.port(), wireSession, r, func(client netip.AddrPort) proctree.Owner {
			checked <- client
			return proctree.OwnerPane
		})
	}()
	p.handshake()
	if got, want := <-checked, p.conn.RemoteAddr().String(); got.String() != want {
		t.Errorf("the check got %v, want the client's end of the connection, %s", got, want)
	}
}
