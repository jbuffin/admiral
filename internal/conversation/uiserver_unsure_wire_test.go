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

// A card is something the engineer answers, so its words must not come from a server nobody can judge.
func TestAConnectionNobodyCanJudgeAddsNoCardToAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		owner proctree.Owner
		cards int
	}{
		"the pane's own":   {proctree.OwnerPane, 2},
		"nobody can judge": {proctree.OwnerUnknown, 0},
	} {
		t.Run(name, func(t *testing.T) {
			p := listen(t)
			r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go func() {
				_ = conversation.ObserveUIServerChecked(ctx, p.port(), wireSession, r,
					func(netip.AddrPort) proctree.Owner { return c.owner })
			}()
			p.handshake()
			p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
			p.recorded(`{"type":"tool.execution_start","id":"a","data":{"toolCallId":"toolu_1","toolName":"bash","arguments":{"command":"ls"}}}`)
			p.recorded(`{"type":"tool.execution_start","id":"b","data":{"toolCallId":"toolu_2","toolName":"ask_user","arguments":{"question":"Delete it?","choices":["No","Yes"]}}}`)
			p.settle(r)

			cards := 0
			for _, it := range r.Items() {
				if it.Tool != nil || it.Question != nil {
					cards++
				}
			}
			if cards != c.cards {
				t.Errorf("%d cards from the server, want %d: %+v", cards, c.cards, r.Items())
			}
			p.detached(cancel)
		})
	}
}
