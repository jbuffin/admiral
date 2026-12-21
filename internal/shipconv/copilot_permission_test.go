package shipconv

// A Copilot permission prompt's answer handle: finding it by conversation item, marking the item answerable, and telling the ship when the terminal answered.

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/ships"
)

const permissionCall = "session.permissions.handlePendingPermissionRequest"

func TestACompletionForAPromptThatWasNeverOpenClearsNothing(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.completed", "req-9", "tc-9")
	s.peer.settle(s.sub, "after")
	// The marker below proves the poll that read the completion is done before the check.
	wantNoMoreTerminalCalls(t, s, ch)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	wantTerminalCall(t, ch)
	s.peer.settle(s.sub, "end")
	wantNoMoreTerminalCalls(t, s, ch)
}

func TestATerminalHookThatBlocksDoesNotStopThePushes(t *testing.T) {
	f := newFixture(t)
	path := f.seedCopilot()
	appendTo(t, path, toolStartLine("ev-1", "tc-1"))
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.svc.TerminalAnswered = func(string, bool) {
		once.Do(func() { close(started) })
		<-release
	}
	t.Cleanup(func() { close(release) })
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	s := openOn(t, f, srv, path, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("within 10s: the hook never ran")
	}
	s.peer.barrier(s.sub, "still pushing") // the poll goroutine is free while the hook waits for its lock
}

func TestADenialTypedInTheTerminalIsToldToTheShip(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	s.peer.permissionEventWith("permission.completed", "req-1", "tc-1", "denied-interactively-by-user")
	wantTerminalCallAs(t, ch, "pilot:denied")
}

func toolStartLine(eventID, callID string) string {
	return fmt.Sprintf(`{"type":"tool.execution_start","id":%q,"parentId":null,"timestamp":"2026-01-02T03:04:07.000Z","data":{"toolCallId":%q,"toolName":"bash","arguments":{"command":"ls"}}}`+"\n", eventID, callID)
}

func (p *wirePeer) permissionEvent(typ, requestID, callID string) {
	p.permissionEventWith(typ, requestID, callID, "approved")
}

func (p *wirePeer) permissionEventWith(typ, requestID, callID, result string) {
	data := map[string]any{"requestId": requestID}
	if typ == "permission.requested" {
		data["permissionRequest"] = map[string]any{"kind": "shell", "toolCallId": callID, "fullCommandText": "ls"}
	} else {
		data["toolCallId"] = callID
		data["result"] = map[string]any{"kind": result}
	}
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
		"type": typ, "ephemeral": true, "id": typ + "-" + requestID, "timestamp": "2026-01-02T03:04:08.000Z", "parentId": nil, "data": data}}})
}

// recoverWith answers the client's two recovery calls, giving pending as the permission prompts asked before it attached.
func (p *wirePeer) recoverWith(pending []map[string]any) {
	p.t.Helper()
	for i := 0; i < 2; i++ {
		m := p.read()
		if m == nil {
			p.t.Fatal("the client sent no recovery call")
		}
		result := map[string]any{}
		if m["method"] == "session.permissions.pendingRequests" {
			result = map[string]any{"items": pending}
		}
		p.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
	}
}

// barrier makes the client read everything sent before it: a reply is pushed once it has.
func (p *wirePeer) barrier(sub *socket, text string) {
	p.t.Helper()
	p.delta("m-"+text, text)
	sub.nextWith(text)
}

// settle is two barriers: the second proves the poll that read what came before the first has finished, hooks included.
func (p *wirePeer) settle(sub *socket, text string) {
	p.t.Helper()
	p.barrier(sub, text+"-1")
	p.barrier(sub, text+"-2")
}

// answerableID reads pushes until an item is pushed answerable, and gives its id.
func (s *socket) answerableID() string {
	s.t.Helper()
	for i := 0; i < 20; i++ {
		m := s.next("a push of an answerable call")
		items, _ := m["items"].([]any)
		for _, it := range items {
			o := it.(map[string]any)
			if tool, _ := o["tool"].(map[string]any); tool != nil && tool["answerable"] == true {
				return o["id"].(string)
			}
		}
	}
	s.t.Fatal("no item was ever pushed answerable")
	return ""
}

// pushedNotAnswerable reads pushes until item id is pushed again without answerable.
func (s *socket) pushedNotAnswerable(id string) {
	s.t.Helper()
	for i := 0; i < 20; i++ {
		m := s.next("a push of the call no longer answerable")
		items, _ := m["items"].([]any)
		for _, it := range items {
			var o struct {
				ID   string `json:"id"`
				Tool *struct {
					Answerable bool `json:"answerable"`
				} `json:"tool"`
			}
			raw, _ := json.Marshal(it)
			if json.Unmarshal(raw, &o) == nil && o.ID == id && o.Tool != nil && !o.Tool.Answerable {
				return
			}
		}
	}
	s.t.Fatalf("item %s was never pushed without answerable", id)
}

// permissionShip is a Copilot ship whose conversation a socket has open and a fake --ui-server has accepted.
type permissionShip struct {
	f    *fixture
	sub  *socket
	peer *wirePeer
	path string
}

func openPermissionShip(t *testing.T, fileCall bool, pending []map[string]any) *permissionShip {
	t.Helper()
	f := newFixture(t)
	path := f.seedCopilot()
	if fileCall {
		appendTo(t, path, toolStartLine("ev-1", "tc-1"))
	}
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	return openOn(t, f, srv, path, pending)
}

func openOn(t *testing.T, f *fixture, srv *fakeUIServer, path string, pending []map[string]any) *permissionShip {
	t.Helper()
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "pilot")
	peer, ok := srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("opening the ship's conversation never dialed its --ui-server")
	}
	peer.attach()
	peer.recoverWith(pending)
	sub.opened("pilot")
	return &permissionShip{f: f, sub: sub, peer: peer, path: path}
}

func TestAPromptOpenedOverTheServerMarksItsCallAnswerableAndFindsItByThatItem(t *testing.T) {
	s := openPermissionShip(t, true, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	id := s.sub.answerableID()

	h, ok := s.f.svc.OpenHandleOfItem("pilot", id)
	if !ok || h.Kind != conversation.HandlePermission || h.RequestID != "req-1" {
		t.Errorf("OpenHandleOfItem(%q) = %+v, %v, want the permission prompt req-1", id, h, ok)
	}
	if h, ok := s.f.svc.OpenHandleOfItem("pilot", "tc-1"); ok {
		t.Errorf("the tool call id found a handle: %+v", h)
	}
	if h, ok := s.f.svc.OpenHandleOfItem("nope", id); ok {
		t.Errorf("another ship found a handle: %+v", h)
	}
}

func TestAPromptAskedBeforeTheClientAttachedIsAnswerableToo(t *testing.T) {
	pending := []map[string]any{{"requestId": "req-1", "request": map[string]any{"toolCallId": "tc-1"}}}
	s := openPermissionShip(t, true, pending)
	s.peer.barrier(s.sub, "read") // the open may already have the call answerable, so no push is waited for
	id := s.f.firstPageAnswerable(t, "pilot")

	if h, ok := s.f.svc.OpenHandleOfItem("pilot", id); !ok || h.RequestID != "req-1" {
		t.Errorf("OpenHandleOfItem(%q) = %+v, %v, want the recovered prompt req-1", id, h, ok)
	}
}

func TestACallTheFileWritesAfterItsPromptOpenedIsStillAnswerable(t *testing.T) {
	s := openPermissionShip(t, false, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	appendTo(t, s.path, toolStartLine("ev-1", "tc-1"))
	id := s.sub.answerableID()

	if h, ok := s.f.svc.OpenHandleOfItem("pilot", id); !ok || h.RequestID != "req-1" {
		t.Errorf("OpenHandleOfItem(%q) = %+v, %v, want req-1", id, h, ok)
	}
}

func TestTheFirstPageMarksTheCallAnswerableWhileItsPromptIsOpen(t *testing.T) {
	s := openPermissionShip(t, true, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.sub.answerableID() // the handle is open once the socket has been pushed the call

	if id := s.f.firstPageAnswerable(t, "pilot"); id != "ev-1" {
		t.Errorf("the first page's answerable item = %q, want ev-1", id)
	}
}

// firstPageAnswerable GETs ship's first page and gives the id of the item it marks answerable.
func (f *fixture) firstPageAnswerable(t *testing.T, ship string) string {
	t.Helper()
	code, _, body := f.get(ship, "")
	var page struct {
		Items []struct {
			ID   string `json:"id"`
			Tool *struct {
				Answerable bool `json:"answerable"`
			} `json:"tool"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil || code != 200 {
		t.Fatalf("GET = %d %s", code, body)
	}
	for _, it := range page.Items {
		if it.Tool != nil && it.Tool.Answerable {
			return it.ID
		}
	}
	t.Fatalf("the first page = %s, want an answerable item", body)
	return ""
}

func TestACallStopsBeingAnswerableWhenItsPromptCloses(t *testing.T) {
	s := openPermissionShip(t, true, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	id := s.sub.answerableID()

	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	s.sub.pushedNotAnswerable(id)
	if h, ok := s.f.svc.OpenHandleOfItem("pilot", id); ok {
		t.Errorf("a closed prompt still has a handle: %+v", h)
	}
}

func TestACallStopsBeingAnswerableWhenTheConnectionDrops(t *testing.T) {
	s := openPermissionShip(t, true, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	id := s.sub.answerableID()

	s.peer.c.Close()
	s.sub.pushedNotAnswerable(id)
	if h, ok := s.f.svc.OpenHandleOfItem("pilot", id); ok {
		t.Errorf("a dropped connection still has a handle: %+v", h)
	}
}

func TestACallInAShipWithRoundsIsFoundByItsRoundPrefixedItemOnTheSocketAndTheFirstPage(t *testing.T) {
	f, r, home := copilotRounds(t)
	r.hist["pilot-name"] = []moor.Round{copilotRound(t, home, 0, 1)}
	path := copilotFile(t, home, sid)
	appendTo(t, path, copilotUser(2)+toolStartLine("ev-1", "tc-1"))
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	f.mu.Lock()
	r.live["pilot"] = 1
	f.mu.Unlock()
	f.svc.ship = func(session string) (ships.Ship, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		h, ok := f.harness[session]
		return ships.Ship{Session: session, Name: session + "-name", Harness: h, Launched: "L1", Fleet: "work"}, ok
	}
	s := openOn(t, f, srv, path, nil)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	id := s.sub.answerableID()

	if id != "r1:ev-1" {
		t.Fatalf("the answerable item = %q, want r1:ev-1", id)
	}
	if h, ok := f.svc.OpenHandleOfItem("pilot", id); !ok || h.RequestID != "req-1" {
		t.Errorf("OpenHandleOfItem(%q) = %+v, %v, want req-1", id, h, ok)
	}
	if page := f.firstPageAnswerable(t, "pilot"); page != "r1:ev-1" {
		t.Errorf("the stitched first page's answerable item = %q, want r1:ev-1", page)
	}
}

// terminalCalls records the ships told a prompt was answered in the terminal; the hook fires from the poll goroutine.
func terminalCalls(f *fixture) chan string {
	ch := make(chan string, 8)
	f.svc.TerminalAnswered = func(session string, denied bool) {
		if denied {
			session += ":denied"
		}
		ch <- session
	}
	return ch
}

func wantTerminalCall(t *testing.T, ch chan string) { t.Helper(); wantTerminalCallAs(t, ch, "pilot") }

func wantTerminalCallAs(t *testing.T, ch chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Errorf("TerminalAnswered = %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("within 10s: TerminalAnswered was never called")
	}
}

// wantNoMoreTerminalCalls has the terminal deny one more prompt: the hook's calls are made in order, so its denial must be the next.
// No other prompt may be open.
func wantNoMoreTerminalCalls(t *testing.T, s *permissionShip, ch chan string) {
	t.Helper()
	s.peer.permissionEvent("permission.requested", "req-last", "tc-last")
	s.peer.permissionEventWith("permission.completed", "req-last", "tc-last", "denied-interactively-by-user")
	wantTerminalCallAs(t, ch, "pilot:denied")
}

func openWithHook(t *testing.T) (*permissionShip, chan string) {
	t.Helper()
	f := newFixture(t)
	path := f.seedCopilot()
	appendTo(t, path, toolStartLine("ev-1", "tc-1"))
	ch := terminalCalls(f)
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	return openOn(t, f, srv, path, nil), ch
}

func TestAPromptAnsweredInTheTerminalTellsTheShip(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")

	wantTerminalCall(t, ch)
	s.peer.settle(s.sub, "after")
	wantNoMoreTerminalCalls(t, s, ch)
}

// answerOverServer answers req-1 as the ship's answer endpoint does, with the server's reply.
func (s *permissionShip) answerOverServer(t *testing.T, success bool) conversation.AnswerOutcome {
	t.Helper()
	result := make(chan conversation.AnswerOutcome, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	go func() { result <- s.f.svc.Answer(ctx, "pilot", "req-1", conversation.ApproveOnce()) }()
	call := s.peer.nextCall(permissionCall)
	s.peer.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "result": map[string]any{"success": success}})
	return <-result
}

func TestAPromptAdmiralAnsweredIsNotReportedAsAnsweredInTheTerminal(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	if o := s.answerOverServer(t, true); o.Status != conversation.Answered {
		t.Fatalf("outcome = %+v, want answered", o)
	}
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	s.peer.settle(s.sub, "first")
	wantNoMoreTerminalCalls(t, s, ch)
	s.peer.permissionEvent("permission.requested", "req-2", "tc-1")
	s.peer.permissionEvent("permission.completed", "req-2", "tc-1")

	wantTerminalCall(t, ch) // req-2's: the only prompt the terminal answered
	s.peer.settle(s.sub, "after")
	wantNoMoreTerminalCalls(t, s, ch)
}

func TestAPromptThatLostTheRaceToTheTerminalIsReportedAsAnsweredThere(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.barrier(s.sub, "read")
	if o := s.answerOverServer(t, false); o.Status != conversation.LostRace {
		t.Fatalf("outcome = %+v, want lost race", o)
	}
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")

	wantTerminalCall(t, ch)
}

func TestATerminalAnswerLeavesTheStopWhileAnotherPermissionPromptIsOpen(t *testing.T) {
	s, ch := openWithHook(t)
	s.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	s.peer.permissionEvent("permission.requested", "req-2", "tc-2")
	s.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	s.peer.settle(s.sub, "first")
	if len(ch) != 0 {
		t.Errorf("TerminalAnswered was called while req-2 is still asking")
	}

	s.peer.permissionEvent("permission.completed", "req-2", "tc-2")
	wantTerminalCall(t, ch)
	s.peer.settle(s.sub, "second")
	wantNoMoreTerminalCalls(t, s, ch)
}
