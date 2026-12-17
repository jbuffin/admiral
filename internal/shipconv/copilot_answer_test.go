package shipconv

// The service's answer handle for a Copilot ship's call, and answering it.

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
)

// nextCall returns the client's next call of method, giving an empty result to any recovery call ahead of it.
func (p *wirePeer) nextCall(method string) map[string]any {
	p.t.Helper()
	for {
		m := p.read()
		if m == nil {
			p.t.Fatalf("the client never sent %s", method)
		}
		switch m["method"] {
		case method:
			return m
		case "session.ui.snapshot", "session.permissions.pendingRequests":
			p.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": map[string]any{}})
		default:
			p.t.Fatalf("the client sent %v, want %s", m, method)
		}
	}
}

func TestCopilotServiceGivesTheShipsAnswerHandleAndSendsTheAnswer(t *testing.T) {
	f := newFixture(t)
	path := f.seedCopilot()
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	sub := dial(t, serve(t, f))

	sub.send("conversation_open", "pilot")
	peer, ok := srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("opening the ship's conversation never dialed its --ui-server")
	}
	peer.attach()
	sub.opened("pilot")
	peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
		"type": "elicitation.requested", "ephemeral": true, "id": "q1", "timestamp": "2026-01-02T03:04:05.000Z", "parentId": nil,
		"data": map[string]any{"requestId": "req-1", "toolCallId": "toolu_1", "message": "Which color?", "requestedSchema": map[string]any{"type": "object"}}}}})
	// The reply pushed after it shows the client has read the question.
	peer.delta("m2", "Hello")
	sub.nextWith("Hello")

	h, ok := f.svc.OpenHandle("pilot", "toolu_1")
	if !ok || h.Kind != conversation.HandleElicitation || h.RequestID != "req-1" || h.Message != "Which color?" {
		t.Fatalf("OpenHandle = %+v, %v", h, ok)
	}
	if h, ok := f.svc.OpenHandle("pilot", "toolu_other"); ok {
		t.Errorf("another call has a handle: %+v", h)
	}
	if h, ok := f.svc.OpenHandle("nope", "toolu_1"); ok {
		t.Errorf("another ship has a handle: %+v", h)
	}
	accept := conversation.AcceptElicitation(map[string]any{"color": "blue"})
	if o := f.svc.Answer(context.Background(), "nope", "req-1", accept); o.Status != conversation.CannotAnswer || o.Reason == "" {
		t.Errorf("answering an unknown ship = %+v, want cannot, with a reason", o)
	}

	result := make(chan conversation.AnswerOutcome, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { result <- f.svc.Answer(ctx, "pilot", h.RequestID, accept) }()
	call := peer.nextCall("session.ui.handlePendingElicitation")
	if params, _ := call["params"].(map[string]any); params["requestId"] != "req-1" || params["sessionId"] != sid {
		t.Errorf("params = %v", params)
	}
	peer.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "result": map[string]any{"success": true}})
	if o := <-result; o.Status != conversation.Answered {
		t.Errorf("outcome = %+v, want answered", o)
	}
}
