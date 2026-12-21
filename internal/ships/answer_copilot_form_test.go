package ships

// A Copilot form is answered through the ship's --ui-server when it holds the call's handle, and in the terminal otherwise.
// The scripted server's wire is pinned in internal/shipconv; here the hooks stand in for it and record what they were sent.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const formSchema = `{"type":"object","properties":{` +
	`"mode":{"type":"string","title":"Mode","enum":["fast","slow"]},` +
	`"checks":{"type":"array","title":"Checks","items":{"type":"string","enum":["lint","unit","e2e"]}},` +
	`"strict":{"type":"boolean","title":"Strict"},` +
	`"workers":{"type":"integer","title":"Workers"},` +
	`"note":{"type":"string","title":"Note"}},"required":["mode","checks","strict","workers"]}`

// formItem is a pending Copilot form that asked through call "toolu_form".
func formItem(id string) conversation.Item {
	return conversation.Item{ID: id, Kind: "question", Question: &conversation.Question{Text: "Fill in the form.", Pending: true, ToolCallID: "toolu_form",
		Fields: []conversation.Field{
			{Name: "mode", Title: "Mode", Kind: conversation.FieldChoice, Required: true, Choices: []conversation.Choice{{Value: "fast", Label: "fast"}, {Value: "slow", Label: "slow"}}},
			{Name: "checks", Title: "Checks", Kind: conversation.FieldChoices, Required: true, Choices: []conversation.Choice{{Value: "lint", Label: "lint"}, {Value: "unit", Label: "unit"}, {Value: "e2e", Label: "e2e"}}},
			{Name: "strict", Title: "Strict", Kind: conversation.FieldBoolean, Required: true},
			{Name: "workers", Title: "Workers", Kind: conversation.FieldNumber, Integer: true, Required: true},
			{Name: "note", Title: "Note", Kind: conversation.FieldText},
		}}}
}

// choiceItem is a pending Copilot question of one single-choice field that asked through call "toolu_form".
func choiceItem(id string) conversation.Item {
	it := askItem(id, true, "Red", "Green", "Blue")
	it.Question.ToolCallID = "toolu_form"
	it.Question.Fields = []conversation.Field{{Name: "color", Kind: conversation.FieldChoice, Required: true,
		Choices: []conversation.Choice{{Value: "red", Label: "Red"}, {Value: "green", Label: "Green"}, {Value: "blue", Label: "Blue"}}}}
	return it
}

// fakeServer is a ship's --ui-server as the answer route sees it: one open handle and one scripted outcome.
type fakeServer struct {
	mu      sync.Mutex
	schema  string
	outcome conversation.AnswerOutcome
	sent    []conversation.Answer
	reqs    []string
}

func (f *fakeServer) calls() (reqs []string, sent []conversation.Answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...), append([]conversation.Answer(nil), f.sent...)
}

// withServer gives the pane's ship an open form handle whose answer ends as outcome; a nil schema means the ship has no handle.
func withServer(p *answerPane, schema string, outcome conversation.AnswerOutcome) *fakeServer {
	f := &fakeServer{schema: schema, outcome: outcome}
	p.s.OpenHandle = func(session, toolCallID string) (conversation.AnswerHandle, bool) {
		if f.schema == "" || toolCallID != "toolu_form" {
			return conversation.AnswerHandle{}, false
		}
		return conversation.AnswerHandle{Kind: conversation.HandleElicitation, RequestID: "req-1", ToolCallID: toolCallID, Message: "Fill in the form.", RequestedSchema: json.RawMessage(f.schema)}, true
	}
	p.s.ServerAnswer = func(_ context.Context, session, requestID string, a conversation.Answer) conversation.AnswerOutcome {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reqs = append(f.reqs, requestID)
		f.sent = append(f.sent, a)
		return f.outcome
	}
	return f
}

func formBody(item, fields string) string {
	return `{"card":"question","reason":"question","item":"` + item + `","fields":` + fields + `}`
}

const goodFields = `{"mode":"fast","checks":["lint","e2e"],"strict":true,"workers":4,"note":"hello"}`

// errorBody is the route's error JSON: the existing {"error"} shape plus a machine-readable code.
func errorBody(t *testing.T, body string) (code, msg string) {
	t.Helper()
	var e struct{ Error, Code string }
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("error body %q is not JSON: %v", body, err)
	}
	return e.Code, e.Error
}

func (p *answerPane) wantNoKeys() {
	p.t.Helper()
	if got := p.sent(""); got != "" {
		p.t.Errorf("sent %q to the pane, want no keys", got)
	}
}

func TestFormAnswerSendsOneAcceptWithTypedContentAndNoKeys(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	srv := withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	id := p.stopID()
	code, body := p.post(`{"card":"question","reason":"question","item":"q","stop_id":"` + id + `","fields":` + goodFields + `}`)
	if code != http.StatusOK || !strings.Contains(body, `"answered":true`) {
		t.Fatalf("the form's answer = %d %s, want 200 answered", code, body)
	}
	reqs, sent := srv.calls()
	if len(sent) != 1 || reqs[0] != "req-1" {
		t.Fatalf("the server got %d answers for %v, want one for req-1", len(sent), reqs)
	}
	v := sent[0].Value()
	content, _ := json.Marshal(v["content"])
	if v["action"] != "accept" || string(content) != `{"checks":["lint","e2e"],"mode":"fast","note":"hello","strict":true,"workers":4}` {
		t.Errorf("answer = %v, want accept with typed content (a number, a boolean, an array)", v)
	}
	p.wantNoKeys()
	if got := p.option(sessionhost.OptStopAnswered); got != id {
		t.Errorf("@admiral-stop-answered = %q, want the stop %q marked as a key answer marks it", got, id)
	}
}

func TestFormAnswerOtherTextIsTheFieldsValueOnOneLine(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	srv := withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	if code, body := p.post(formBody("q", `{"mode":"turbo\nmode","checks":[],"strict":false,"workers":1}`)); code != http.StatusOK {
		t.Fatalf("an Other value = %d %s, want 200", code, body)
	}
	_, sent := srv.calls()
	if len(sent) != 1 {
		t.Fatalf("answers sent = %d", len(sent))
	}
	content, _ := sent[0].Value()["content"].(map[string]any)
	if mode, _ := content["mode"].(string); strings.Contains(mode, "\n") || !strings.HasPrefix(mode, "turbo") {
		t.Errorf("mode = %q, want the Other text on one line", mode)
	}
}

func TestFormAnswerLostRaceIsAnsweredInTheTerminal(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.LostRace})
	p.needsYou("question")
	code, body := p.post(formBody("q", goodFields))
	if c, _ := errorBody(t, body); code != http.StatusConflict || c != "answered_in_terminal" {
		t.Errorf("a lost race = %d %s, want 409 with code answered_in_terminal", code, body)
	}
	p.wantNoKeys()
}

func TestFormAnswerTheServerCannotTakeGoesToTheTerminalWithAReason(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "Method not found"})
	p.needsYou("question")
	id := p.stopID()
	code, body := p.post(`{"card":"question","reason":"question","item":"q","stop_id":"` + id + `","fields":` + goodFields + `}`)
	c, msg := errorBody(t, body)
	if code != http.StatusConflict || c != "answer_in_terminal" || msg == "" || strings.Contains(msg, "\n") {
		t.Errorf("a form the server can't take = %d %s, want 409 answer_in_terminal with a one-line why", code, body)
	}
	p.wantNoKeys()
	if got := p.option(sessionhost.OptStopAnswered); got != "" {
		t.Errorf("@admiral-stop-answered = %q after a refused answer, want it undone", got)
	}
}

func TestSingleChoiceTheServerCannotTakeFallsBackToKeys(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{choiceItem("q")})
	srv := withServer(p, `{"type":"object","properties":{"color":{"type":"string","enum":["red","green","blue"]}},"required":["color"]}`,
		conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "Method not found"})
	p.needsYou("question")
	if code, body := p.post(`{"card":"question","reason":"question","item":"q","option":2}`); code != http.StatusOK {
		t.Fatalf("option 2 after the server could not take it = %d %s, want 200 by keys", code, body)
	}
	if reqs, _ := srv.calls(); len(reqs) != 1 {
		t.Errorf("the server was asked %d times, want once before the keys", len(reqs))
	}
	if got := p.sent(downEnter); got != downEnter {
		t.Errorf("fallback sent %q, want Down then Enter %q", got, downEnter)
	}
}

func TestSingleChoiceWithAnOpenHandleGoesToTheServerNotKeys(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{choiceItem("q")})
	srv := withServer(p, `{"type":"object","properties":{"color":{"type":"string","enum":["red","green","blue"]}},"required":["color"]}`,
		conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	if code, body := p.post(`{"card":"question","reason":"question","item":"q","option":2}`); code != http.StatusOK {
		t.Fatalf("option 2 = %d %s, want 200", code, body)
	}
	_, sent := srv.calls()
	if len(sent) != 1 {
		t.Fatalf("answers sent = %d, want 1", len(sent))
	}
	if content, _ := json.Marshal(sent[0].Value()["content"]); string(content) != `{"color":"green"}` {
		t.Errorf("content = %s, want the choice's raw value, not its label", content)
	}
	p.wantNoKeys()
}

func TestFormAnswerWithNoHandleIsAnsweredInTheTerminal(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	srv := withServer(p, "", conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	code, body := p.post(formBody("q", goodFields))
	if c, msg := errorBody(t, body); code != http.StatusConflict || c != "answer_in_terminal" || msg == "" {
		t.Errorf("a form with no handle = %d %s, want 409 answer_in_terminal", code, body)
	}
	if reqs, _ := srv.calls(); len(reqs) != 0 {
		t.Errorf("the server was asked %v with no handle", reqs)
	}
	p.wantNoKeys()
}

func TestSingleChoiceWithNoHandleStillAnswersByKeys(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{choiceItem("q")})
	withServer(p, "", conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	if code, body := p.post(`{"card":"question","reason":"question","item":"q","option":3}`); code != http.StatusOK {
		t.Fatalf("option 3 with no handle = %d %s, want 200 by keys", code, body)
	}
	if want := downEnter[:3] + downEnter[:3] + "\r"; p.sent(want) != want {
		t.Errorf("no-handle answer sent %q, want Down, Down, Enter", p.sent(""))
	}
}

func TestFormAnswerThatDoesNotFitTheSchemaIsRefusedAndSendsNothing(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string]string{
		"a missing required field":      `{"mode":"fast","checks":["lint"],"strict":true}`,
		"a boolean sent as a string":    `{"mode":"fast","checks":["lint"],"strict":"yes","workers":1}`,
		"a number sent as a string":     `{"mode":"fast","checks":["lint"],"strict":true,"workers":"4"}`,
		"a fraction for an integer":     `{"mode":"fast","checks":["lint"],"strict":true,"workers":1.5}`,
		"a string for an array":         `{"mode":"fast","checks":"lint","strict":true,"workers":1}`,
		"a field the schema lacks":      `{"mode":"fast","checks":["lint"],"strict":true,"workers":1,"extra":"x"}`,
		"a free string over 4000 runes": `{"mode":"fast","checks":["lint"],"strict":true,"workers":1,"note":"` + strings.Repeat("n", 4001) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
			srv := withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
			p.needsYou("question")
			// A whole answer is taken, so a 400 below is about the fields and not the body's shape.
			if code, body := p.post(formBody("q", goodFields)); code != http.StatusOK {
				t.Fatalf("the control answer = %d %s, want 200", code, body)
			}
			p.needsYou("question")
			if code, body := p.post(formBody("q", fields)); code != http.StatusBadRequest {
				t.Errorf("%s = %d %s, want 400", name, code, body)
			}
			if reqs, _ := srv.calls(); len(reqs) != 1 {
				t.Errorf("%s reached the server: %v, want only the control answer", name, reqs)
			}
			p.wantNoKeys()
		})
	}
}

func TestFormAnswerWithNoRequiredListNeedsEveryField(t *testing.T) {
	t.Parallel()
	schema := `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"boolean"}}}`
	it := conversation.Item{ID: "q", Kind: "question", Question: &conversation.Question{Text: "Fill in.", Pending: true, ToolCallID: "toolu_form", Fields: []conversation.Field{
		{Name: "a", Kind: conversation.FieldText, Required: true}, {Name: "b", Kind: conversation.FieldBoolean, Required: true}}}}
	p := newAnswerPane(t, "copilot", []conversation.Item{it})
	srv := withServer(p, schema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	if code, body := p.post(formBody("q", `{"a":"x"}`)); code != http.StatusBadRequest {
		t.Errorf("one of two fields with no required list = %d %s, want 400", code, body)
	}
	if code, body := p.post(formBody("q", `{"a":"x","b":false}`)); code != http.StatusOK {
		t.Errorf("both fields = %d %s, want 200", code, body)
	}
	if reqs, _ := srv.calls(); len(reqs) != 1 {
		t.Errorf("server asked %d times, want once", len(reqs))
	}
}

func TestFormAnswerTakesFourLongMultiByteFieldsWithinTheBodyCap(t *testing.T) {
	t.Parallel()
	schema := `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"},"c":{"type":"string"},"d":{"type":"string"}},"required":["a","b","c","d"]}`
	fields := make([]conversation.Field, 0, 4)
	for _, n := range []string{"a", "b", "c", "d"} {
		fields = append(fields, conversation.Field{Name: n, Kind: conversation.FieldText, Required: true})
	}
	it := conversation.Item{ID: "q", Kind: "question", Question: &conversation.Question{Text: "Fill in.", Pending: true, ToolCallID: "toolu_form", Fields: fields}}
	p := newAnswerPane(t, "copilot", []conversation.Item{it})
	srv := withServer(p, schema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	// Each emoji escapes to 12 bytes of JSON, so the body is far past the old 64 KiB cap.
	long := strings.Repeat(`\ud83d\ude00`, 4000)
	body := formBody("q", `{"a":"`+long+`","b":"`+long+`","c":"`+long+`","d":"`+long+`"}`)
	if code, msg := p.post(body); code != http.StatusOK {
		t.Fatalf("four 4,000-character fields = %d %.200s, want 200", code, msg)
	}
	if reqs, _ := srv.calls(); len(reqs) != 1 {
		t.Errorf("server asked %d times, want once", len(reqs))
	}
}

func TestFormAnswerKeepsTheKeyPathsGates(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{
		formItem("stale"), formItem("q")})
	srv := withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
	// The pane is not at a question: nothing is sent to the server.
	if code, body := p.post(formBody("q", goodFields)); code != http.StatusConflict {
		t.Errorf("a form answer while the pane is working = %d %s, want 409", code, body)
	}
	p.needsYou("question")
	if code, body := p.post(formBody("stale", goodFields)); code != http.StatusConflict {
		t.Errorf("an answer to an older pending form = %d %s, want 409", code, body)
	}
	if reqs, _ := srv.calls(); len(reqs) != 0 {
		t.Errorf("a refused answer reached the server: %v", reqs)
	}
	p.wantNoKeys()
}

func TestAnswersKeepWorkingForAFormlessQuestionBody(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("question")
	// `answers` is Claude's shape; a Copilot form never takes it.
	if code, body := p.post(`{"card":"question","reason":"question","item":"q","answers":[{"options":[1]}]}`); code != http.StatusConflict {
		t.Errorf("answers for a Copilot form = %d %s, want 409", code, body)
	}
	p.wantNoKeys()
}

// notification:elicitation_dialog is the pane's reason for ask_user's dialog too, so the server path takes it as it takes question.
func TestFormAnswerIsTakenOnTheElicitationDialogReason(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
	srv := withServer(p, formSchema, conversation.AnswerOutcome{Status: conversation.Answered})
	p.needsYou("notification:elicitation_dialog")
	body := `{"card":"question","reason":"notification:elicitation_dialog","item":"q","fields":` + goodFields + `}`
	if code, msg := p.post(body); code != http.StatusOK {
		t.Fatalf("a form answer on the elicitation dialog reason = %d %s, want 200", code, msg)
	}
	if reqs, _ := srv.calls(); len(reqs) != 1 {
		t.Errorf("server asked %d times, want once", len(reqs))
	}
	p.wantNoKeys()
}
