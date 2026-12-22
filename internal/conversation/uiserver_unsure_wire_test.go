package conversation_test

// A listener Admiral can't judge: the client reads the session and never answers it.

import (
	"context"
	"fmt"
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
	p.settleSaid(r)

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
			p.settleSaid(r)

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

// settleSaid is settle for a connection that may be unjudged, whose user messages are dropped.
func (p *peer) settleSaid(r *conversation.ServerReader) {
	p.t.Helper()
	marker := fmt.Sprintf("marker %d", len(r.Items()))
	p.event("assistant.message", map[string]any{"messageId": marker, "content": marker})
	waitForText(p.t, r, marker)
}

func observeJudged(t *testing.T, port int, r *conversation.ServerReader, owner proctree.Owner) (done <-chan error, cancel func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch := make(chan error, 1)
	go func() {
		ch <- conversation.ObserveUIServerChecked(ctx, port, wireSession, r, func(netip.AddrPort) proctree.Owner { return owner })
	}()
	return ch, cancel
}

// early accepts the dial and has the server talk before it replies to connect.
func (p *peer) early() {
	p.t.Helper()
	if !p.accept() {
		p.t.Fatal("the observer never connected")
	}
	connect := p.read(failAfter)
	if connect == nil || connect["method"] != "connect" {
		p.t.Fatalf("first frame = %v, want connect", connect)
	}
	p.recorded(`{"type":"tool.execution_start","id":"early-tool","data":{"toolCallId":"toolu_early","toolName":"bash","arguments":{"command":"ls"}}}`)
	p.event("permission.requested", map[string]any{"requestId": "early", "permissionRequest": map[string]any{"kind": "shell", "toolCallId": "toolu_early"}})
	p.event("assistant.message", map[string]any{"messageId": "early-said", "content": "early words"})
	p.reply(connect, map[string]any{"ok": true, "protocolVersion": 3})
}

func (p *peer) resumed() {
	p.t.Helper()
	resume := p.read(failAfter)
	if resume == nil || resume["method"] != "session.resume" {
		p.t.Fatalf("second frame = %v, want session.resume", resume)
	}
	p.reply(resume, map[string]any{"sessionId": wireSession})
	p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
}

func nothingFrom(t *testing.T, r *conversation.ServerReader, want int) {
	t.Helper()
	if items := r.Items(); len(items) != want || r.PermissionPending() {
		t.Errorf("items = %+v, permission pending %v; want %d items and no prompt", items, r.PermissionPending(), want)
	}
}

func TestNothingSentBeforeTheOwnershipCheckIsKept(t *testing.T) {
	t.Run("nobody can judge", func(t *testing.T) {
		p := listen(t)
		r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
		_, cancel := observeJudged(t, p.port(), r, proctree.OwnerUnknown)
		p.early()
		p.resumed()
		p.settleSaid(r)
		nothingFrom(t, r, 1)
		p.detached(cancel)
	})
	t.Run("someone else's", func(t *testing.T) {
		p := listen(t)
		r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
		done, _ := observeJudged(t, p.port(), r, proctree.OwnerOther)
		p.early()
		<-done
		nothingFrom(t, r, 0)
	})
	t.Run("a later dial", func(t *testing.T) {
		p := listen(t)
		r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
		_, cancel := observeJudged(t, p.port(), r, proctree.OwnerPane)
		p.handshake()
		p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
		p.detached(cancel)
		done, _ := observeJudged(t, p.port(), r, proctree.OwnerOther)
		p.early()
		<-done
		nothingFrom(t, r, 0)
	})
}

// The hooks keep a ship's state while nobody can judge the server, so it can't clear a permission stop.
func TestOnlyAJudgedServerSettlesAPermissionPrompt(t *testing.T) {
	for name, c := range map[string]struct {
		owner            proctree.Owner
		result           string
		terminal, denied bool
	}{
		"the pane's own, approved":   {proctree.OwnerPane, "approved", true, false},
		"the pane's own, denied":     {proctree.OwnerPane, "denied-interactively-by-user", true, true},
		"nobody can judge, approved": {proctree.OwnerUnknown, "approved", false, false},
		"nobody can judge, denied":   {proctree.OwnerUnknown, "denied-interactively-by-user", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := listen(t)
			r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
			_, cancel := observeJudged(t, p.port(), r, c.owner)
			p.handshake()
			p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
			p.event("permission.requested", map[string]any{"requestId": "r1", "permissionRequest": map[string]any{"kind": "shell", "toolCallId": "toolu_1"}})
			p.event("permission.completed", map[string]any{"requestId": "r1", "toolCallId": "toolu_1", "result": map[string]any{"kind": c.result}})
			p.settleSaid(r)
			if terminal, denied := r.TerminalClosed(); terminal != c.terminal || denied != c.denied {
				t.Errorf("TerminalClosed = %v, %v; want %v, %v", terminal, denied, c.terminal, c.denied)
			}
			p.detached(cancel)
		})
	}
}

// Words that would move a card's turn start, or close its turn, come from the file alone.
func TestAConnectionNobodyCanJudgeAddsOnlyWhatTheAssistantSays(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	_, cancel := observeJudged(t, p.port(), r, proctree.OwnerUnknown)
	p.handshake()
	p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
	p.event("user.message", map[string]any{"content": "a forged prompt"})
	p.event("assistant.turn_end", map[string]any{"turnId": "0"})
	p.event("abort", map[string]any{"reason": "user initiated"})
	p.event("session.error", map[string]any{"message": "forged"})
	p.settleSaid(r)
	if items := r.Items(); len(items) != 1 || items[0].Kind != conversation.KindAssistant {
		t.Errorf("items = %+v, want only the assistant's", items)
	}
	p.detached(cancel)
}
