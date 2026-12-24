package conversation_test

// The Copilot --ui-server client's answer handles and answers against a scripted peer.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/proctree"
)

// Captured from Copilot CLI 1.0.128, long fields cut.
const (
	colorAsked = `{"type":"elicitation.requested","data":{"requestId":"a97c81ba-191a-451d-9c88-1abc52afdafa","message":"Red or blue?","requestedSchema":{"type":"object","properties":{"color":{"type":"string","title":"Your choice","enum":["red","blue"],"default":"red"}}},"toolCallId":"toolu_014rNWgSA1iE8QmnW4Md16kn","_meta":{"github.com/copilot/ask-user-images":{"version":1,"imageAttachmentConstraints":{"allowedMimeTypes":["image/png","image/jpeg","image/webp","image/gif"],"maxCount":50,"maxBytesPerImage":3145728},"fieldNames":["color"]}}},"ephemeral":true,"id":"41a1c4ae-6145-4b20-b845-07f926235a0c","timestamp":"2026-12-17T18:26:40.196Z","parentId":"03a47ed1-84c3-49bd-a96b-0a2fa62d01fc"}`
	colorDone  = `{"type":"elicitation.completed","data":{"requestId":"a97c81ba-191a-451d-9c88-1abc52afdafa","action":"accept","content":{"color":"red"}},"ephemeral":true,"id":"a20e71ad-aad7-4760-b786-1dfb589396a5","timestamp":"2026-12-17T18:26:44.556Z","parentId":"79178f75-f116-4e9b-821f-2014c29c87d3"}`
	probeAsked = `{"type":"permission.requested","data":{"requestId":"80a9aeb5-ce7b-44bf-b81a-2aef920da912","permissionRequest":{"kind":"shell","toolCallId":"toolu_01UiP7K1W4eYnrnBLLHJpdGt","fullCommandText":"touch probe.txt","intention":"Create empty probe.txt file"},"promptRequest":{"kind":"commands","fullCommandText":"touch probe.txt","intention":"Create empty probe.txt file","commandIdentifiers":["touch"],"canOfferSessionApproval":true,"toolCallId":"toolu_01UiP7K1W4eYnrnBLLHJpdGt"},"assistedApprovalAssessment":{"status":"not-run","reason":"inactive"},"agentMode":"interactive","permissionMode":"manual"},"id":"cde90011-286e-4ce1-9f21-d50c2d9c5282","timestamp":"2026-12-17T18:27:00.007Z","parentId":"a5b73eaa-efb7-430f-a9f9-f57250ef14b5"}`
	probeDone  = `{"type":"permission.completed","data":{"requestId":"80a9aeb5-ce7b-44bf-b81a-2aef920da912","toolCallId":"toolu_01UiP7K1W4eYnrnBLLHJpdGt","result":{"kind":"approved"}},"id":"57255738-16bd-4332-adab-2f6b67568eac","timestamp":"2026-12-17T18:27:05.932Z","parentId":"eff02ffe-0b3d-4476-bdcb-aeecacbdb2c8"}`
)

// Recorded from Copilot CLI 1.0.124: a refusal with feedback, and a command assisted approval settled.
const (
	rmAsked    = `{"type":"permission.requested","data":{"requestId":"0ce2b392-2ccf-40d2-80d0-c6aa1907525e","permissionRequest":{"kind":"shell","toolCallId":"toolu_01DdKByyk9qncuG8rvRu5Sau","fullCommandText":"rm -rf sub","intention":"Remove sub directory"},"promptRequest":{"kind":"commands","fullCommandText":"rm -rf sub","intention":"Remove sub directory","commandIdentifiers":["rm"],"canOfferSessionApproval":true,"toolCallId":"toolu_01DdKByyk9qncuG8rvRu5Sau"},"permissionMode":"manual"},"id":"5b27510c-dc42-43aa-9cdf-f2cf2be41499","timestamp":"2026-12-10T22:55:06.585Z","parentId":"9dcf7a96-c89c-4145-81d0-4386bfb3ab88"}`
	rmDone     = `{"type":"permission.completed","data":{"requestId":"0ce2b392-2ccf-40d2-80d0-c6aa1907525e","toolCallId":"toolu_01DdKByyk9qncuG8rvRu5Sau","result":{"kind":"denied-interactively-by-user","feedback":"Do not delete it; list it with ls instead."}},"id":"8f473967-8dbf-471e-9170-50846b4d2a70","timestamp":"2026-12-10T22:55:15.298Z","parentId":"1e371682-6c36-4442-a64f-1203252486a6"}`
	touchAsked = `{"type":"permission.requested","data":{"requestId":"dad32ca5-3945-449b-a219-1e6399dd66b5","permissionRequest":{"kind":"shell","toolCallId":"toolu_019Rp8TWXegS1E99SQbBujuu","fullCommandText":"touch sub/probe.txt"},"promptRequest":{"kind":"commands","fullCommandText":"touch sub/probe.txt","toolCallId":"toolu_019Rp8TWXegS1E99SQbBujuu"},"permissionMode":"assisted","resolvedByHook":true},"id":"25f04aff-0070-41bd-a9c7-5d55312f87ea","timestamp":"2026-12-10T22:54:52.979Z","parentId":"4445645f-871f-4028-8698-15af7f93ab04"}`
	touchDone  = `{"type":"permission.completed","data":{"requestId":"dad32ca5-3945-449b-a219-1e6399dd66b5","decisionSource":"assisted_approval","result":{"kind":"approved"},"toolCallId":"toolu_019Rp8TWXegS1E99SQbBujuu"},"id":"f3073298-5ae7-4506-9294-9448c11c3b51","timestamp":"2026-12-10T22:54:52.981Z","parentId":"25f04aff-0070-41bd-a9c7-5d55312f87ea"}`
)

// Built from Copilot 1.0.128's generated types: no user_input event has been recorded.
const (
	inputAsked = `{"type":"user_input.requested","data":{"requestId":"ui-req-1","question":"Which branch?","choices":["main","next"],"allowFreeform":true,"toolCallId":"toolu_input_1"},"ephemeral":true,"id":"ui-1","timestamp":"2026-12-11T10:00:00.000Z","parentId":null}`
	inputDone  = `{"type":"user_input.completed","data":{"requestId":"ui-req-1","answer":"next","wasFreeform":false},"ephemeral":true,"id":"ui-2","timestamp":"2026-12-11T10:00:05.000Z","parentId":"ui-1"}`
	urlAsked   = `{"type":"elicitation.requested","data":{"requestId":"url-req-1","message":"Sign in","mode":"url","url":"https://example.invalid/login","toolCallId":"toolu_url_1"},"ephemeral":true,"id":"url-1","timestamp":"2026-12-11T10:01:00.000Z","parentId":null}`
)

const (
	colorReq, colorCall = "a97c81ba-191a-451d-9c88-1abc52afdafa", "toolu_014rNWgSA1iE8QmnW4Md16kn"
	probeReq, probeCall = "80a9aeb5-ce7b-44bf-b81a-2aef920da912", "toolu_01UiP7K1W4eYnrnBLLHJpdGt"
	rmReq, rmCall       = "0ce2b392-2ccf-40d2-80d0-c6aa1907525e", "toolu_01DdKByyk9qncuG8rvRu5Sau"
	touchReq, touchCall = "dad32ca5-3945-449b-a219-1e6399dd66b5", "toolu_019Rp8TWXegS1E99SQbBujuu"
	inputReq, inputCall = "ui-req-1", "toolu_input_1"
)

// failAfter only bounds a test that is going to fail.
const failAfter = 5 * time.Second

var emptyRecovery = map[string]any{
	"session.ui.snapshot":                 map[string]any{"pendingElicitationRequests": []any{}, "pendingUserInputRequests": []any{}},
	"session.permissions.pendingRequests": map[string]any{"items": []any{}},
}

func (p *peer) recorded(event string) {
	p.t.Helper()
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": wireSession, "event": json.RawMessage(event)}})
}

// settle returns once the reader has applied everything the peer sent before this call: it sends a marker
// message and waits for it, since the client reads frames in order.
func (p *peer) settle(r *conversation.ServerReader) {
	p.t.Helper()
	marker := fmt.Sprintf("marker %d", len(r.Items()))
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": wireSession, "event": map[string]any{
		"type": "user.message", "id": marker, "timestamp": "2026-12-11T10:00:00.000Z", "parentId": nil, "data": map[string]any{"content": marker}}}})
	waitForText(p.t, r, marker)
}

func waitForText(t *testing.T, r *conversation.ServerReader, text string) {
	t.Helper()
	timeout := time.After(failAfter)
	for {
		applied := conversation.NextApplied(r)
		for _, it := range r.Items() {
			if it.Text == text {
				return
			}
		}
		select {
		case <-applied:
		case <-timeout:
			t.Fatalf("%q never reached the reader", text)
		}
	}
}

// next returns the client's next call of method, giving an empty result to any recovery call ahead of it.
func (p *peer) next(method string) map[string]any {
	p.t.Helper()
	for {
		m := p.read(failAfter)
		if m == nil {
			p.t.Fatalf("the client never sent %s", method)
		}
		got, _ := m["method"].(string)
		if got == method {
			return m
		}
		result, recovery := emptyRecovery[got]
		if !recovery {
			p.t.Fatalf("the client sent %v, want %s", m, method)
		}
		p.reply(m, result)
	}
}

// recover answers the two recovery calls, in whichever order they come, and returns them.
func (p *peer) recover(snapshot, pending any) []map[string]any {
	p.t.Helper()
	results := map[string]any{"session.ui.snapshot": snapshot, "session.permissions.pendingRequests": pending}
	var calls []map[string]any
	for len(results) > 0 {
		m := p.read(failAfter)
		if m == nil {
			p.t.Fatalf("after session.resume the client never asked for %v", keys(results))
		}
		method, _ := m["method"].(string)
		result, ok := results[method]
		if !ok {
			p.t.Fatalf("the client sent %v, want one of %v", m, keys(results))
		}
		delete(results, method)
		if want := map[string]any{"sessionId": wireSession}; !reflect.DeepEqual(m["params"], want) {
			p.t.Errorf("%s params = %v, want %v", method, m["params"], want)
		}
		p.reply(m, result)
		calls = append(calls, m)
	}
	return calls
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// detached ends the client and fails if it sent anything but recovery calls before detaching.
func (p *peer) detached(cancel func()) {
	p.t.Helper()
	cancel()
	// Nothing is answered: the client has closed, and a reply would reset the connection, which on
	// Windows drops the detach still unread.
	for {
		m := p.read(failAfter)
		if m == nil {
			p.t.Fatal("the client never sent session.detach")
		}
		method, _ := m["method"].(string)
		if method == "session.detach" {
			return
		}
		if _, recovery := emptyRecovery[method]; !recovery {
			p.t.Fatalf("the client sent %v, want session.detach", m)
		}
	}
}

func observeOwned(t *testing.T, port int, r *conversation.ServerReader) (done <-chan error, cancel func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch := make(chan error, 1)
	go func() {
		ch <- conversation.ObserveUIServerChecked(ctx, port, wireSession, r, func(netip.AddrPort) proctree.Owner { return proctree.OwnerPane })
	}()
	return ch, cancel
}

// attached is a client on an owned connection that has finished its handshake.
func attached(t *testing.T) (*peer, *conversation.ServerReader, <-chan error, func()) {
	t.Helper()
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	done, cancel := observeOwned(t, p.port(), r)
	p.handshake()
	return p, r, done, cancel
}

func answering(r *conversation.ServerReader, requestID string, a conversation.Answer) <-chan conversation.AnswerOutcome {
	out := make(chan conversation.AnswerOutcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*failAfter)
		defer cancel()
		out <- r.Answer(ctx, requestID, a)
	}()
	return out
}

func outcome(t *testing.T, ch <-chan conversation.AnswerOutcome) conversation.AnswerOutcome {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(failAfter):
		t.Fatal("the answer never returned")
		return conversation.AnswerOutcome{}
	}
}

func ended(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(failAfter):
		t.Fatal("the client did not notice the drop")
	}
}

func wantJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(got, &g) != nil || !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s, want %s", what, got, want)
	}
}

func wantNoHandle(t *testing.T, r *conversation.ServerReader, requestID, toolCallID string) {
	t.Helper()
	if h, ok := r.HandleByRequest(requestID); ok {
		t.Errorf("request %s has a handle: %+v", requestID, h)
	}
	if h, ok := r.Handle(toolCallID); ok {
		t.Errorf("call %s has a handle: %+v", toolCallID, h)
	}
}

func openHandle(t *testing.T, r *conversation.ServerReader, requestID, toolCallID string, kind conversation.HandleKind) conversation.AnswerHandle {
	t.Helper()
	h, ok := r.Handle(toolCallID)
	if !ok {
		t.Fatalf("call %s has no handle", toolCallID)
	}
	if h.Kind != kind || h.RequestID != requestID || h.ToolCallID != toolCallID {
		t.Errorf("handle = %s %s %s, want %s %s %s", h.Kind, h.RequestID, h.ToolCallID, kind, requestID, toolCallID)
	}
	if _, ok := r.HandleByRequest(requestID); !ok {
		t.Errorf("request %s has no handle", requestID)
	}
	return h
}

// howEnded reads the end of a closed item by its call, and checks the lookup by request agrees.
func howEnded(t *testing.T, r *conversation.ServerReader, requestID, toolCallID string, kind conversation.HandleKind) conversation.HandleEnd {
	t.Helper()
	e, ok := r.Ended(toolCallID)
	if !ok {
		t.Fatalf("no record of how call %s ended", toolCallID)
	}
	if e.Kind != kind || e.RequestID != requestID || e.ToolCallID != toolCallID {
		t.Errorf("end = %s %s %s, want %s %s %s", e.Kind, e.RequestID, e.ToolCallID, kind, requestID, toolCallID)
	}
	if byReq, ok := r.EndedByRequest(requestID); !ok || !reflect.DeepEqual(byReq, e) {
		t.Errorf("EndedByRequest = %+v, %v; want %+v", byReq, ok, e)
	}
	return e
}

func TestAnswerHandleOpensOnAFormAndClosesWithTheTerminalsAnswer(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(colorAsked)
	p.settle(r)
	h := openHandle(t, r, colorReq, colorCall, conversation.HandleElicitation)
	if h.Message != "Red or blue?" {
		t.Errorf("message = %q", h.Message)
	}
	wantJSON(t, "requestedSchema", h.RequestedSchema,
		`{"type":"object","properties":{"color":{"type":"string","title":"Your choice","enum":["red","blue"],"default":"red"}}}`)

	p.recorded(colorDone)
	p.settle(r)
	wantNoHandle(t, r, colorReq, colorCall)
	e := howEnded(t, r, colorReq, colorCall, conversation.HandleElicitation)
	if e.Action != "accept" {
		t.Errorf("action = %q, want accept", e.Action)
	}
	wantJSON(t, "content", e.Content, `{"color":"red"}`)
}

func TestAnswerHandleOpensOnAPermissionAndClosesWithItsResult(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(rmAsked)
	p.settle(r)
	h := openHandle(t, r, rmReq, rmCall, conversation.HandlePermission)
	wantJSON(t, "permissionRequest", h.PermissionRequest,
		`{"kind":"shell","toolCallId":"toolu_01DdKByyk9qncuG8rvRu5Sau","fullCommandText":"rm -rf sub","intention":"Remove sub directory"}`)
	wantJSON(t, "promptRequest", h.PromptRequest,
		`{"kind":"commands","fullCommandText":"rm -rf sub","intention":"Remove sub directory","commandIdentifiers":["rm"],"canOfferSessionApproval":true,"toolCallId":"toolu_01DdKByyk9qncuG8rvRu5Sau"}`)

	p.recorded(rmDone)
	p.settle(r)
	wantNoHandle(t, r, rmReq, rmCall)
	wantJSON(t, "result", howEnded(t, r, rmReq, rmCall, conversation.HandlePermission).Result,
		`{"kind":"denied-interactively-by-user","feedback":"Do not delete it; list it with ls instead."}`)
}

func TestAnswerHandleOpensOnAUserInputAndClosesWithItsAnswer(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(inputAsked)
	p.settle(r)
	h := openHandle(t, r, inputReq, inputCall, conversation.HandleUserInput)
	if h.Question != "Which branch?" || !reflect.DeepEqual(h.Choices, []string{"main", "next"}) || !h.AllowFreeform {
		t.Errorf("handle = %q %v freeform=%v", h.Question, h.Choices, h.AllowFreeform)
	}

	p.recorded(inputDone)
	p.settle(r)
	wantNoHandle(t, r, inputReq, inputCall)
	if e := howEnded(t, r, inputReq, inputCall, conversation.HandleUserInput); e.Answer != "next" || e.WasFreeform {
		t.Errorf("end = %q freeform=%v, want next, not freeform", e.Answer, e.WasFreeform)
	}
}

func TestAnswerHandleIsNotMadeForAURLElicitation(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(urlAsked)
	p.recorded(colorAsked) // the form beside it shows the client does make handles
	p.settle(r)
	openHandle(t, r, colorReq, colorCall, conversation.HandleElicitation)
	wantNoHandle(t, r, "url-req-1", "toolu_url_1")
}

func TestAnswerHandleIsNeverMadeForAPermissionAssistedApprovalSettles(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(touchAsked)
	p.settle(r)
	wantNoHandle(t, r, touchReq, touchCall)

	p.recorded(touchDone)
	p.settle(r)
	wantNoHandle(t, r, touchReq, touchCall)
	wantJSON(t, "result", howEnded(t, r, touchReq, touchCall, conversation.HandlePermission).Result, `{"kind":"approved"}`)
}

// Both results are shaped as Copilot 1.0.128 returned them; user input and URL mode come from its types.
func TestAnswerHandlesPendingBeforeTheClientAttachedAreRecovered(t *testing.T) {
	p, r, _, _ := attached(t)
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.lifecycle", "params": map[string]any{"type": "session.updated", "sessionId": wireSession}})
	schema := map[string]any{"type": "object", "properties": map[string]any{"color": map[string]any{"type": "string"}}}
	form := map[string]any{"mode": "form", "message": "Red or blue?", "requestedSchema": schema, "toolCallId": colorCall}
	nameless := map[string]any{"mode": "form", "message": "Which name?", "requestedSchema": schema} // toolCallId is optional
	p.recover(map[string]any{
		"pendingElicitationRequests": []any{
			map[string]any{"requestId": colorReq, "request": form},
			map[string]any{"requestId": "nameless-req", "request": nameless},
			map[string]any{"requestId": "url-req-1", "request": map[string]any{"mode": "url", "message": "Sign in", "url": "https://example.invalid/login", "elicitationId": "e1"}},
		},
		"pendingUserInputRequests": []any{map[string]any{"requestId": inputReq, "request": map[string]any{
			"question": "Which branch?", "choices": []string{"main", "next"}, "allowFreeform": true, "toolCallId": inputCall}}},
		"pendingExitPlanModeRequests": []any{map[string]any{"requestId": "plan-1", "request": map[string]any{"requestId": "plan-1", "summary": "s"}}},
	}, map[string]any{"items": []any{map[string]any{"requestId": probeReq,
		"request": map[string]any{"kind": "commands", "toolCallId": probeCall, "fullCommandText": "touch probe.txt",
			"intention": "Create empty probe.txt file", "commandIdentifiers": []string{"touch"}, "canOfferSessionApproval": true},
		"assistedApprovalAssessment": map[string]any{"status": "not-run", "reason": "inactive"}}}})
	p.settle(r)

	if h := openHandle(t, r, colorReq, colorCall, conversation.HandleElicitation); h.Message != "Red or blue?" {
		t.Errorf("recovered form's message = %q", h.Message)
	} else {
		wantJSON(t, "requestedSchema", h.RequestedSchema, `{"type":"object","properties":{"color":{"type":"string"}}}`)
	}
	if h, ok := r.HandleByRequest("nameless-req"); !ok || h.Message != "Which name?" || h.ToolCallID != "" {
		t.Errorf("form with no call = %+v, %v", h, ok)
	}
	if h, ok := r.Handle(""); ok {
		t.Errorf("the empty call id found %+v", h)
	}
	perm := openHandle(t, r, probeReq, probeCall, conversation.HandlePermission)
	wantJSON(t, "promptRequest", perm.PromptRequest, `{"kind":"commands","toolCallId":"toolu_01UiP7K1W4eYnrnBLLHJpdGt","fullCommandText":"touch probe.txt","intention":"Create empty probe.txt file","commandIdentifiers":["touch"],"canOfferSessionApproval":true}`)
	if in := openHandle(t, r, inputReq, inputCall, conversation.HandleUserInput); in.Question != "Which branch?" || !in.AllowFreeform {
		t.Errorf("recovered user input = %+v", in)
	}
	for _, id := range []string{"url-req-1", "plan-1"} {
		if h, ok := r.HandleByRequest(id); ok {
			t.Errorf("%s has a handle: %+v", id, h)
		}
	}

	// A recovered item answered in the terminal closes like any other.
	p.recorded(colorDone)
	p.recorded(probeDone)
	p.settle(r)
	wantNoHandle(t, r, colorReq, colorCall)
	wantNoHandle(t, r, probeReq, probeCall)
	if e := howEnded(t, r, colorReq, colorCall, conversation.HandleElicitation); e.Action != "accept" {
		t.Errorf("recovered form's action = %q", e.Action)
	}
	wantJSON(t, "result", howEnded(t, r, probeReq, probeCall, conversation.HandlePermission).Result, `{"kind":"approved"}`)
}

func TestAnswerHandlesGoWithTheConnectionAndComeBackOnReattach(t *testing.T) {
	p, r, done, _ := attached(t)
	p.recorded(colorAsked)
	p.settle(r)
	openHandle(t, r, colorReq, colorCall, conversation.HandleElicitation)

	p.conn.Close()
	ended(t, done)
	wantNoHandle(t, r, colorReq, colorCall)
	if o := r.Answer(context.Background(), colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"})); o.Status != conversation.CannotAnswer || o.Reason == "" {
		t.Errorf("answer with no connection = %+v, want cannot, with a reason", o)
	}

	observeOwned(t, p.port(), r)
	p.handshake()
	p.recover(emptyRecovery["session.ui.snapshot"], map[string]any{"items": []any{map[string]any{"requestId": rmReq,
		"request": map[string]any{"kind": "commands", "toolCallId": rmCall}}}})
	p.settle(r)
	openHandle(t, r, rmReq, rmCall, conversation.HandlePermission)
	wantNoHandle(t, r, colorReq, colorCall) // the server no longer lists it
}

func TestAnswerHandlesStillComeFromEventsWhenRecoveryFails(t *testing.T) {
	refused := map[string]any{"error": map[string]any{"code": -32601, "message": "Unhandled method"}}
	for name, reply := range map[string]map[string]any{
		"an older server": refused,
		"an empty result": {"result": map[string]any{}},
		"no reply":        nil,
	} {
		t.Run(name, func(t *testing.T) {
			p, r, _, _ := attached(t)
			for range emptyRecovery {
				call := p.read(failAfter)
				if call == nil || emptyRecovery[fmt.Sprint(call["method"])] == nil {
					t.Fatalf("the client sent %v, want a recovery call", call)
				}
				if reply != nil {
					msg := map[string]any{"jsonrpc": "2.0", "id": call["id"]}
					for k, v := range reply {
						msg[k] = v
					}
					p.send(msg)
				}
			}
			p.recorded(colorAsked)
			p.settle(r)
			openHandle(t, r, colorReq, colorCall, conversation.HandleElicitation)
		})
	}
}

func TestAnswerSendsTheCallForEachKindAndReportsItAnswered(t *testing.T) {
	for _, c := range []struct {
		name, asked, requestID, method, field, want string
		answer                                      conversation.Answer
	}{
		{"accepted form", colorAsked, colorReq, "session.ui.handlePendingElicitation", "result",
			`{"action":"accept","content":{"color":"blue"}}`, conversation.AcceptElicitation(map[string]any{"color": "blue"})},
		{"approve once", rmAsked, rmReq, "session.permissions.handlePendingPermissionRequest", "result",
			`{"kind":"approve-once"}`, conversation.ApproveOnce()},
		{"reject with feedback", rmAsked, rmReq, "session.permissions.handlePendingPermissionRequest", "result",
			`{"kind":"reject","feedback":"List it instead."}`, conversation.Reject("List it instead.")},
		{"reject", rmAsked, rmReq, "session.permissions.handlePendingPermissionRequest", "result",
			`{"kind":"reject"}`, conversation.Reject("")},
		{"user input", inputAsked, inputReq, "session.ui.handlePendingUserInput", "response",
			`{"answer":"release","wasFreeform":true}`, conversation.UserInputAnswer("release", true)},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, r, _, cancel := attached(t)
			p.recorded(c.asked)
			p.settle(r)
			result := answering(r, c.requestID, c.answer)
			call := p.next(c.method)
			params, _ := json.Marshal(call["params"])
			wantJSON(t, "params", params, fmt.Sprintf(`{"sessionId":%q,"requestId":%q,%q:%s}`, wireSession, c.requestID, c.field, c.want))
			p.reply(call, map[string]any{"success": true})
			if o := outcome(t, result); o.Status != conversation.Answered {
				t.Errorf("outcome = %+v, want answered", o)
			}
			p.detached(cancel)
		})
	}
}

func TestAnswerReportsALostRaceAndWhyItCannot(t *testing.T) {
	for _, c := range []struct {
		name   string
		reply  map[string]any
		status conversation.AnswerStatus
		reason string
	}{
		{"already answered", map[string]any{"result": map[string]any{"success": false}}, conversation.LostRace, ""},
		{"method not found", map[string]any{"error": map[string]any{"code": -32601, "message": "Unhandled method session.ui.handlePendingElicitation"}}, // as 1.0.128 words it
			conversation.CannotAnswer, "Unhandled method session.ui.handlePendingElicitation"},
		{"any other error", map[string]any{"error": map[string]any{"code": -32603, "message": "Session not found"}},
			conversation.CannotAnswer, "Session not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, r, _, _ := attached(t)
			p.recorded(colorAsked)
			p.settle(r)
			result := answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
			call := p.next("session.ui.handlePendingElicitation")
			c.reply["jsonrpc"], c.reply["id"] = "2.0", call["id"]
			p.send(c.reply)
			o := outcome(t, result)
			if o.Status != c.status || !strings.Contains(o.Reason, c.reason) {
				t.Errorf("outcome = %+v, want status %v with reason %q", o, c.status, c.reason)
			}
		})
	}
}

// The server sends the reply and the completed event in either order.
func TestAnswerOutcomeHoldsWhicheverOfReplyAndCompletedEventComesFirst(t *testing.T) {
	for _, c := range []struct {
		name, asked, completed, requestID, method string
		answer                                    conversation.Answer
	}{
		{"form", colorAsked, colorDone, colorReq, "session.ui.handlePendingElicitation",
			conversation.AcceptElicitation(map[string]any{"color": "red"})},
		{"permission", probeAsked, probeDone, probeReq, "session.permissions.handlePendingPermissionRequest", conversation.ApproveOnce()},
	} {
		for _, completedFirst := range []bool{true, false} {
			for success, status := range map[bool]conversation.AnswerStatus{true: conversation.Answered, false: conversation.LostRace} {
				t.Run(fmt.Sprintf("%s completed first=%v success=%v", c.name, completedFirst, success), func(t *testing.T) {
					p, r, _, _ := attached(t)
					p.recorded(c.asked)
					p.settle(r)
					result := answering(r, c.requestID, c.answer)
					call := p.next(c.method)
					if completedFirst {
						p.recorded(c.completed)
						p.settle(r)
					}
					p.reply(call, map[string]any{"success": success})
					if o := outcome(t, result); o.Status != status {
						t.Errorf("outcome = %+v, want status %v", o, status)
					}
					if !completedFirst {
						p.recorded(c.completed)
						p.settle(r)
					}
					if h, ok := r.HandleByRequest(c.requestID); ok {
						t.Errorf("still open: %+v", h)
					}
					if _, ok := r.EndedByRequest(c.requestID); !ok {
						t.Error("no record of how it ended")
					}
				})
			}
		}
	}
}

func TestAnswerThatFitsNoOpenHandleSendsNothing(t *testing.T) {
	p, r, _, cancel := attached(t)
	p.recorded(colorAsked)
	p.recorded(rmAsked)
	p.recorded(rmDone)
	p.settle(r)

	accept := conversation.AcceptElicitation(map[string]any{"color": "blue"})
	for name, c := range map[string]struct {
		requestID string
		answer    conversation.Answer
		status    conversation.AnswerStatus
		unsure    bool
	}{
		"an unknown request":              {requestID: "nope", answer: accept, status: conversation.CannotAnswer},
		"a tool call id for a request id": {requestID: colorCall, answer: accept, status: conversation.CannotAnswer},
		// Nobody saw this prompt end, so it may have been taken elsewhere: no keys for a permission.
		"an unknown permission request": {requestID: "nope", answer: conversation.ApproveOnce(), status: conversation.CannotAnswer, unsure: true},
		// The reader saw this one end: someone answered it first.
		"a closed handle":                  {requestID: rmReq, answer: conversation.ApproveOnce(), status: conversation.LostRace},
		"a permission answer for a form":   {requestID: colorReq, answer: conversation.ApproveOnce(), status: conversation.CannotAnswer},
		"the zero answer":                  {requestID: colorReq, status: conversation.CannotAnswer},
		"a user-input answer for the form": {requestID: colorReq, answer: conversation.UserInputAnswer("blue", false), status: conversation.CannotAnswer},
	} {
		o := outcome(t, answering(r, c.requestID, c.answer))
		if o.Status != c.status || o.Unsure != c.unsure || (o.Status != conversation.LostRace && o.Reason == "") {
			t.Errorf("%s: outcome = %+v, want status %v and unsure %v, with a reason", name, o, c.status, c.unsure)
		}
	}
	p.detached(cancel)
}

func TestAnswerIsRefusedOnAConnectionNobodyChecked(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	_, cancel := observe(t, p.port(), r)
	p.handshake()
	p.recorded(colorAsked)
	p.settle(r)

	o := outcome(t, answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"})))
	if o.Status != conversation.CannotAnswer || o.Reason == "" {
		t.Errorf("outcome = %+v, want cannot, with a reason", o)
	}
	p.detached(cancel)
}

func TestAnswerIsRefusedWhenTheOwnershipCheckSaysNo(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	done := make(chan error, 1)
	go func() {
		done <- conversation.ObserveUIServerChecked(context.Background(), p.port(), wireSession, r, func(netip.AddrPort) proctree.Owner { return proctree.OwnerOther })
	}()
	if !p.accept() {
		t.Fatal("the client never connected")
	}
	connect := p.read(failAfter)
	if connect == nil || connect["method"] != "connect" {
		t.Fatalf("first frame = %v, want connect", connect)
	}
	p.recorded(colorAsked) // a foreign server offers something to answer
	p.reply(connect, map[string]any{"ok": true})
	ended(t, done)

	o := r.Answer(context.Background(), colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
	if o.Status != conversation.CannotAnswer || o.Reason == "" {
		t.Errorf("outcome = %+v, want cannot, with a reason", o)
	}
	if m := p.read(failAfter); m != nil {
		t.Errorf("the client sent %v after a failed check, want nothing", m)
	}
}

func TestAnswerInFlightNeverStopsEventsAndResponsesAreMatchedByID(t *testing.T) {
	p := listen(t)
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	_, cancel := observeOwned(t, p.port(), r)
	connect, resume := p.handshake()
	recovery := p.recover(emptyRecovery["session.ui.snapshot"], emptyRecovery["session.permissions.pendingRequests"])
	p.recorded(colorAsked)
	p.recorded(rmAsked)
	p.settle(r)

	form := answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
	formCall := p.next("session.ui.handlePendingElicitation")
	perm := answering(r, rmReq, conversation.ApproveOnce())
	permCall := p.next("session.permissions.handlePendingPermissionRequest")

	p.recorded(inputAsked)
	p.settle(r)
	openHandle(t, r, inputReq, inputCall, conversation.HandleUserInput)
	select {
	case o := <-form:
		t.Fatalf("the form's answer returned %+v before the server replied", o)
	case o := <-perm:
		t.Fatalf("the permission's answer returned %+v before the server replied", o)
	default:
	}

	p.reply(permCall, map[string]any{"success": false})
	if o := outcome(t, perm); o.Status != conversation.LostRace {
		t.Errorf("the permission's outcome = %+v, want lost the race", o)
	}
	p.reply(formCall, map[string]any{"success": true})
	if o := outcome(t, form); o.Status != conversation.Answered {
		t.Errorf("the form's outcome = %+v, want answered", o)
	}

	cancel()
	seen := map[any]bool{}
	for _, call := range append(recovery, connect, resume, formCall, permCall, p.next("session.detach")) {
		if seen[call["id"]] {
			t.Errorf("request id %v was used twice, last by %v", call["id"], call["method"])
		}
		seen[call["id"]] = true
	}
}

func TestAnswerInFlightWhenTheConnectionDropsIsUnconfirmed(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(colorAsked)
	p.settle(r)
	result := answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
	p.next("session.ui.handlePendingElicitation")
	p.conn.Close()
	if o := outcome(t, result); o.Status != conversation.CannotAnswer || !o.Unsure || o.Reason == "" {
		t.Errorf("outcome = %+v, want unconfirmed, with a reason", o)
	}
}

func TestAnswerThatTheServerRepliesToWithoutASuccessFieldIsUnconfirmed(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(colorAsked)
	p.settle(r)
	result := answering(r, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
	call := p.next("session.ui.handlePendingElicitation")
	p.reply(call, map[string]any{})
	if o := outcome(t, result); o.Status != conversation.CannotAnswer || !o.Unsure || o.Reason == "" {
		t.Errorf("outcome = %+v, want unconfirmed, with a reason", o)
	}
}

func TestAnswerThatTheServerNeverRepliesToIsUnconfirmedWhenItsContextEnds(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(colorAsked)
	p.settle(r)
	ctx, stop := context.WithCancel(context.Background())
	out := make(chan conversation.AnswerOutcome, 1)
	go func() {
		out <- r.Answer(ctx, colorReq, conversation.AcceptElicitation(map[string]any{"color": "blue"}))
	}()
	p.next("session.ui.handlePendingElicitation")
	stop()
	if o := outcome(t, out); o.Status != conversation.CannotAnswer || !o.Unsure || o.Reason == "" {
		t.Errorf("outcome = %+v, want unconfirmed, with a reason", o)
	}
}

func TestAnswerThatFailsAfterTheReaderSawTheRequestEndIsALostRace(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(rmAsked)
	p.settle(r)
	result := answering(r, rmReq, conversation.ApproveOnce())
	call := p.next("session.permissions.handlePendingPermissionRequest")
	p.recorded(rmDone) // the terminal answered while the reply was on its way
	p.settle(r)
	p.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "error": map[string]any{"code": -32603, "message": "Request not found"}})
	if o := outcome(t, result); o.Status != conversation.LostRace {
		t.Errorf("outcome = %+v, want lost the race: the request ended before the answer failed", o)
	}
}

func TestAnswerOutcomeSaysWhetherTheAnswerMayHaveLandedOrItsPromptHadClosed(t *testing.T) {
	accept := conversation.AcceptElicitation(map[string]any{"color": "blue"})
	t.Run("a closed handle", func(t *testing.T) {
		p, r, _, _ := attached(t)
		p.recorded(rmAsked)
		p.recorded(rmDone)
		p.settle(r)
		if o := outcome(t, answering(r, rmReq, conversation.ApproveOnce())); !o.Closed || o.Unsure {
			t.Errorf("outcome = %+v, want closed and not unsure", o)
		}
	})
	t.Run("an unknown request", func(t *testing.T) {
		p, r, _, _ := attached(t)
		p.settle(r)
		if o := outcome(t, answering(r, "nope", accept)); o.Closed || o.Unsure {
			t.Errorf("outcome = %+v, want neither flag", o)
		}
	})
	for _, c := range []struct {
		name   string
		reply  map[string]any
		unsure bool
	}{
		{"a JSON-RPC error", map[string]any{"error": map[string]any{"code": -32601, "message": "Method not found"}}, false},
		{"a reply with no success", map[string]any{"result": map[string]any{}}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, r, _, _ := attached(t)
			p.recorded(colorAsked)
			p.settle(r)
			result := answering(r, colorReq, accept)
			call := p.next("session.ui.handlePendingElicitation")
			c.reply["jsonrpc"], c.reply["id"] = "2.0", call["id"]
			p.send(c.reply)
			if o := outcome(t, result); o.Closed || o.Unsure != c.unsure {
				t.Errorf("outcome = %+v, want unsure %v and not closed", o, c.unsure)
			}
		})
	}
	t.Run("a connection that drops after the send", func(t *testing.T) {
		p, r, _, _ := attached(t)
		p.recorded(colorAsked)
		p.settle(r)
		result := answering(r, colorReq, accept)
		p.next("session.ui.handlePendingElicitation")
		p.conn.Close()
		if o := outcome(t, result); o.Closed || !o.Unsure {
			t.Errorf("outcome = %+v, want unsure", o)
		}
	})
}

func TestAPromptAdmiralHasAnsweredDoesNotHideOneClosedInTheTerminal(t *testing.T) {
	p, r, _, _ := attached(t)
	p.recorded(probeAsked)
	p.recorded(rmAsked)
	p.settle(r)
	ch := answering(r, probeReq, conversation.ApproveOnce())
	p.reply(p.next("session.permissions.handlePendingPermissionRequest"), map[string]any{"success": true})
	if o := outcome(t, ch); o.Status != conversation.Answered {
		t.Fatalf("answering the first prompt = %+v", o)
	}
	p.recorded(rmDone)
	p.settle(r)

	if terminal, denied := r.TerminalClosed(); !terminal || !denied {
		t.Errorf("TerminalClosed() = %v, %v, want the denial typed in the terminal", terminal, denied)
	}
}

// Enter would go into any of these, and Admiral has no handle to answer the plan or the URL form.
func TestSandboxOffSeesEveryOpenPrompt(t *testing.T) {
	p, r, _, _ := attached(t)
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.lifecycle", "params": map[string]any{"type": "session.updated", "sessionId": wireSession}})
	open := func(want bool, when string) {
		t.Helper()
		p.settle(r)
		if got := r.PromptOpen(); got != want {
			t.Errorf("PromptOpen = %v %s, want %v", got, when, want)
		}
	}
	open(false, "with nothing asked")
	for _, c := range []struct {
		prompt string
		data   map[string]any
	}{
		{"elicitation", map[string]any{"requestId": "form-1", "mode": "form", "message": "Red or blue?"}},
		{"elicitation", map[string]any{"requestId": "url-1", "mode": "url", "message": "Sign in"}},
		{"user_input", map[string]any{"requestId": "input-1", "question": "Which branch?"}},
		{"exit_plan_mode", map[string]any{"requestId": "plan-2", "summary": "s"}},
		{"auto_mode_switch", map[string]any{"requestId": "switch-1"}},
		{"auto_mode_recovery_consent", map[string]any{"requestId": "consent-1"}},
		{"session_limits_exhausted", map[string]any{"requestId": "limit-1"}},
		{"sampling", map[string]any{"requestId": "sample-1"}},
	} {
		p.event(c.prompt+".requested", c.data)
		open(true, "after "+c.prompt+".requested")
		p.event(c.prompt+".completed", map[string]any{"requestId": c.data["requestId"]})
		open(false, "after "+c.prompt+".completed")
	}
	plan := map[string]any{"requestId": "plan-1", "request": map[string]any{"requestId": "plan-1", "summary": "s"}}
	p.recover(map[string]any{"pendingExitPlanModeRequests": []any{plan}}, map[string]any{"items": []any{}})
	open(true, "with a plan asked before Admiral attached")
}
