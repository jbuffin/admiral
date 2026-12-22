package shipconv

// A ship whose --ui-server Admiral can't judge: its conversation is read live and nothing is answered.

import (
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
)

func TestCopilotUIServerNobodyCanJudgeIsReadAndGivesNoAnswerHandle(t *testing.T) {
	for name, owns := range map[string]func(string, int, netip.AddrPort) proctree.Owner{
		"before the dial": ownedBy(proctree.OwnerUnknown),
		"only after connecting": func(_ string, _ int, client netip.AddrPort) proctree.Owner {
			if client.IsValid() {
				return proctree.OwnerUnknown
			}
			return proctree.OwnerPane
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.svc.owns = owns
			path := f.seedCopilot()
			srv := newFakeUIServer(t)
			f.uiServerShip("pilot", path, srv.port())
			sub := dial(t, serve(t, f))

			sub.send("conversation_open", "pilot")
			peer, ok := srv.accepted(5 * time.Second)
			if !ok {
				t.Fatal("the ship's --ui-server was never dialed to be read")
			}
			peer.attach()
			sub.opened("pilot")
			peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
				"type": "elicitation.requested", "ephemeral": true, "id": "q1", "timestamp": "2026-01-02T03:04:05.000Z", "parentId": nil,
				"data": map[string]any{"requestId": "req-1", "toolCallId": "toolu_1", "message": "Which color?", "requestedSchema": map[string]any{"type": "object"}}}}})
			// The reply pushed after it shows the client has read the question.
			peer.delta("m2", "Hello")
			sub.nextWith("Hello")

			if h, ok := f.svc.OpenHandle("pilot", "toolu_1"); ok {
				t.Errorf("a server nobody can judge gave an answer handle: %+v", h)
			}
		})
	}
}

func TestCopilotUIServerNobodyCanJudgeGetsNoAllowRuleAnswer(t *testing.T) {
	for _, c := range []struct{ name, unjudged, judged, want string }{
		{"approved in the terminal", "approved", "denied-interactively-by-user", "pilot:denied"},
		{"denied in the terminal", "denied-interactively-by-user", "approved", "pilot"},
	} {
		t.Run(c.name, func(t *testing.T) { unjudgedSettlesNothing(t, c.unjudged, c.judged, c.want) })
	}
}

func unjudgedSettlesNothing(t *testing.T, unjudged, judgedResult, want string) {
	r := newRuledShip(t, "shell(go test)")
	var judged atomic.Bool
	r.f.svc.owns = func(string, int, netip.AddrPort) proctree.Owner {
		if judged.Load() {
			return proctree.OwnerPane
		}
		return proctree.OwnerUnknown
	}
	r.start(t)
	peer := r.dialed(t)
	sub := dial(t, serve(t, r.f))
	sub.send("conversation_open", "pilot")
	sub.opened("pilot")

	peer.asks("req-1", nil, "go test")
	peer.settle(sub, "asked")
	_, page, _ := r.f.get("pilot", "")
	for _, it := range page.Items {
		if h, ok := r.f.svc.OpenHandleOfItem("pilot", it.ID); ok {
			t.Errorf("item %s of a server nobody can judge gave an answer handle: %+v", it.ID, h)
		}
	}
	peer.permissionEventWith("permission.completed", "req-1", callOf("req-1"), unjudged)
	// The client reads this end of file after its own writes, so what is left to read is all it sent.
	if err := peer.c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	for m := peer.read(); m != nil; m = peer.read() {
		if m["method"] == permissionCall {
			t.Errorf("a rule answered a server nobody can judge: %v", m)
		}
	}
	// The next dial can be judged and answers the other way, so a report of the answer above would show here first.
	judged.Store(true)
	next := r.dialed(t)
	next.asks("req-2", nil, "rm file")
	next.permissionEventWith("permission.completed", "req-2", callOf("req-2"), judgedResult)
	wantTerminalCallAs(t, r.terminal, want)
	select {
	case card := <-r.cards:
		t.Errorf("a card says the prompt was answered: %+v", card)
	default:
	}
}
