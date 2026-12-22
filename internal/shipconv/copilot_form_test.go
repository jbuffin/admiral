package shipconv

// A pending Copilot form is served with its fields, and with a line saying why only the terminal can answer it when no answer channel exists.

import (
	"encoding/json"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/ships"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type formQuestion struct {
	Unanswerable string `json:"unanswerable"`
	Pending      bool   `json:"pending"`
	Fields       []struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"fields"`
}

func askUserStart(call, args string) string {
	return `{"type":"tool.execution_start","id":"s-` + call + `","parentId":null,"timestamp":"2026-01-02T03:04:07.000Z","data":{"toolCallId":"` + call + `","toolName":"ask_user","arguments":` + args + `}}` + "\n"
}

const (
	twoFieldForm    = `{"message":"Pick a mode.","requestedSchema":{"properties":{"mode":{"type":"string","enum":["fast","slow"]},"note":{"type":"string"}},"required":["mode"]}}`
	oneChoiceForm   = `{"message":"Pick a mode.","requestedSchema":{"type":"object","properties":{"mode":{"type":"string","enum":["fast","slow"]}}}}`
	unknownKindForm = `{"message":"Describe it.","requestedSchema":{"type":"object","properties":{"target":{"type":"object"}}}}`
)

// pendingQuestion is the conversation page's newest pending question, as the API serves it.
func (f *fixture) pendingQuestion(name string) formQuestion {
	f.t.Helper()
	mux := http.NewServeMux()
	f.svc.Routes(mux)
	var page struct {
		Items []struct {
			Kind     string       `json:"kind"`
			Question formQuestion `json:"question"`
		} `json:"items"`
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships/"+name+"/conversation", nil))
	body := rec.Body.String()
	if rec.Code != 200 || json.Unmarshal([]byte(body), &page) != nil {
		f.t.Fatalf("GET conversation = %d %s", rec.Code, body)
	}
	for i := len(page.Items) - 1; i >= 0; i-- {
		if page.Items[i].Kind == "question" && page.Items[i].Question.Pending {
			return page.Items[i].Question
		}
	}
	f.t.Fatalf("no pending question in %s", body)
	return formQuestion{}
}

func TestPendingFormWithNoServerIsServedWithItsFieldsAndANoAnswerChannelReason(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.seedCopilot()
	f.copilotShip("pilot", path)
	appendTo(t, path, askUserStart("toolu_form", twoFieldForm))
	q := f.pendingQuestion("pilot")
	if len(q.Fields) != 2 || q.Fields[0].Name != "mode" || q.Fields[0].Kind != "choice" || q.Fields[1].Name != "note" || q.Fields[1].Kind != "text" {
		t.Errorf("fields = %+v, want mode (choice) then note (text)", q.Fields)
	}
	if q.Unanswerable == "" || strings.Contains(q.Unanswerable, "\n") {
		t.Errorf("unanswerable = %q, want one line saying the ship has no answer channel", q.Unanswerable)
	}
}

func TestPendingSingleChoiceWithNoServerStaysAnswerableByKeys(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.seedCopilot()
	f.copilotShip("pilot", path)
	appendTo(t, path, askUserStart("toolu_form", oneChoiceForm))
	if q := f.pendingQuestion("pilot"); q.Unanswerable != "" {
		t.Errorf("unanswerable = %q for a one-field single choice, which keys answer", q.Unanswerable)
	}
}

func TestPendingFormOfAnUnknownKindIsServedWithItsOwnReason(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.seedCopilot()
	f.copilotShip("pilot", path)
	appendTo(t, path, askUserStart("toolu_form", unknownKindForm))
	q := f.pendingQuestion("pilot")
	if !strings.Contains(q.Unanswerable, "target") || !strings.Contains(q.Unanswerable, "object") {
		t.Errorf("unanswerable = %q, want the field and kind named, not the no-channel line", q.Unanswerable)
	}
}

func TestPendingFormWithAnOpenHandleCarriesNoReason(t *testing.T) {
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
		"data": map[string]any{"requestId": "req-1", "toolCallId": "toolu_1", "message": "Pick a mode.", "requestedSchema": map[string]any{"type": "object"}}}}})
	peer.delta("m2", "Hello")
	sub.nextWith("Hello")
	appendTo(t, path, askUserStart("toolu_1", twoFieldForm))
	if _, ok := f.svc.OpenHandle("pilot", "toolu_1"); !ok {
		t.Fatal("the ship has no handle for the call")
	}
	if q := f.pendingQuestion("pilot"); q.Unanswerable != "" || len(q.Fields) != 2 {
		t.Errorf("question = %+v, want its two fields and no reason while the handle is open", q)
	}
}

// questionPush is the unanswerable line of the next question item pushed to the subscriber, read to one deadline.
func (s *socket) questionPush(within time.Duration) (string, bool) {
	s.t.Helper()
	end := time.After(within)
	for {
		select {
		case m := <-s.in:
			items, _ := m["items"].([]any)
			for _, it := range items {
				o, _ := it.(map[string]any)
				if o["kind"] == "question" {
					q, _ := o["question"].(map[string]any)
					line, _ := q["unanswerable"].(string)
					return line, true
				}
			}
		case <-end:
			return "", false
		}
	}
}

// answerSnapshot replies to the observer's catch-up calls, telling it the form is open as it was asked before the ship was opened.
func (p *wirePeer) answerSnapshot(requestID, toolCallID, schema string) {
	p.t.Helper()
	for {
		m := p.read()
		if m == nil {
			p.t.Fatal("the observer never asked for the session's snapshot")
		}
		result := map[string]any{}
		if m["method"] == "session.ui.snapshot" {
			var sch any
			_ = json.Unmarshal([]byte(schema), &sch)
			result = map[string]any{"pendingElicitationRequests": []any{map[string]any{"requestId": requestID,
				"request": map[string]any{"toolCallId": toolCallID, "message": "Pick a mode.", "requestedSchema": sch}}}}
		}
		p.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
		if m["method"] == "session.ui.snapshot" {
			return
		}
	}
}

func TestFormPendingBeforeTheShipIsOpenedLosesItsReasonWhenTheHandleArrivesByCatchUp(t *testing.T) {
	f := newFixture(t)
	path := f.seedCopilot()
	appendTo(t, path, askUserStart("toolu_1", twoFieldForm))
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
	if q := f.pendingQuestion("pilot"); q.Unanswerable == "" {
		t.Fatal("the page read before the server answered has no reason, so the test proves nothing")
	}
	peer.answerSnapshot("req-1", "toolu_1", `{"type":"object","properties":{"mode":{"type":"string","enum":["fast","slow"]},"note":{"type":"string"}},"required":["mode"]}`)
	line, pushed := sub.questionPush(5 * time.Second)
	if !pushed || line != "" {
		t.Errorf("question pushed = %v with reason %q, want the question pushed again with no reason once its handle opened", pushed, line)
	}
}

func TestStitchedPageOfAWokenShipCarriesTheNoAnswerChannelReason(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := withRounds(f)
	r.hist["live-name"] = []moor.Round{r.round(0, "zero a")}
	path := f.seedCopilot()
	appendTo(t, path, askUserStart("toolu_1", twoFieldForm))
	f.copilotShip("live", path)
	f.mu.Lock()
	r.live["live"] = 1
	f.mu.Unlock()
	f.svc.ship = func(session string) (ships.Ship, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		h, ok := f.harness[session]
		return ships.Ship{Session: session, Name: session + "-name", Harness: h, Launched: "L1", Fleet: "work"}, ok
	}
	if q := f.pendingQuestion("live"); q.Unanswerable == "" || len(q.Fields) != 2 {
		t.Errorf("question = %+v, want its fields and the no-channel reason on the stitched page too", q)
	}
}

func TestPendingSingleChoiceOfTenOptionsWithNoServerCarriesTheReason(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.seedCopilot()
	f.copilotShip("pilot", path)
	appendTo(t, path, askUserStart("toolu_form", `{"message":"Pick.","requestedSchema":{"type":"object","properties":{"n":{"type":"string","enum":["1","2","3","4","5","6","7","8","9","10"]}}}}`))
	if q := f.pendingQuestion("pilot"); q.Unanswerable == "" {
		t.Error("a choice of ten has no keys past the ninth and no server, yet carries no reason")
	}
}
