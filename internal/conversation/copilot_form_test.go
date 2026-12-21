package conversation_test

// A Copilot ask_user form decodes to its fields in schema order, whichever way it reaches the decoder.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
)

func askUserLine(t *testing.T, id string, args string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": "tool.execution_start", "id": "s-" + id, "timestamp": "2026-11-11T20:00:00.000Z",
		"data": map[string]any{"toolCallId": id, "toolName": "ask_user", "arguments": json.RawMessage(args)}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func decodeForm(t *testing.T, args string) *conversation.Question {
	t.Helper()
	items := readLines(t, askUserLine(t, "call-1", args))
	if len(items) != 1 || items[0].Kind != conversation.KindQuestion || items[0].Question == nil {
		t.Fatalf("ask_user %s = %+v, want one question", args, items)
	}
	return items[0].Question
}

// The posting form of a review: a five-way choice with a default and an optional free string. The start event's copy of the
// schema has no "type":"object", so "is an object" is judged by JSON kind.
const reviewForm = `{"message":"How should the review be posted?","requestedSchema":{"properties":{` +
	`"action":{"type":"string","title":"Action","oneOf":[{"const":"comment","title":"Comment"},{"const":"request_changes","title":"Request changes"},{"const":"approve","title":"Approve"},{"const":"edit","title":"Edit first"},{"const":"none","title":"Do not post"}],"default":"comment"},` +
	`"edits":{"type":"string","title":"Edits"}},"required":["action"]}}`

func wantReviewForm(t *testing.T, q *conversation.Question) {
	t.Helper()
	if len(q.Fields) != 2 {
		t.Fatalf("fields = %+v, want action and edits", q.Fields)
	}
	action, edits := q.Fields[0], q.Fields[1]
	if action.Name != "action" || action.Title != "Action" || action.Kind != conversation.FieldChoice || !action.Required {
		t.Errorf("first field = %+v, want the required single choice action", action)
	}
	var got []string
	for _, c := range action.Choices {
		got = append(got, c.Value+"="+c.Label)
	}
	if want := "comment=Comment,request_changes=Request changes,approve=Approve,edit=Edit first,none=Do not post"; strings.Join(got, ",") != want {
		t.Errorf("action choices = %v, want %s", got, want)
	}
	if edits.Name != "edits" || edits.Title != "Edits" || edits.Kind != conversation.FieldText || edits.Required || len(edits.Choices) != 0 {
		t.Errorf("second field = %+v, want the optional free string edits", edits)
	}
	if q.Unanswerable != "" {
		t.Errorf("unanswerable = %q, want none for a form of known kinds", q.Unanswerable)
	}
}

func TestCopilotReviewPostingFormDecodesToItsTwoFields(t *testing.T) {
	wantReviewForm(t, decodeForm(t, reviewForm))
}

func TestCopilotFormFromTheServerStreamDecodesLikeTheFile(t *testing.T) {
	r := conversation.NewServerReader(conversation.Options{Harness: "copilot"})
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": "s", "event": json.RawMessage(
		strings.TrimSpace(askUserLine(t, "call-1", reviewForm)))}})
	if err != nil {
		t.Fatal(err)
	}
	r.Feed(b)
	items := r.Items()
	if len(items) != 1 || items[0].Question == nil {
		t.Fatalf("stream items = %+v, want one question", items)
	}
	wantReviewForm(t, items[0].Question)
}

func TestCopilotFormKeepsSchemaOrderAndCarriesTheCallID(t *testing.T) {
	q := decodeForm(t, `{"message":"Fill in.","requestedSchema":{"type":"object","properties":{"zeta":{"type":"string"},"alpha":{"type":"boolean"},"mid":{"type":"integer"},"beta":{"type":"string"},"omega":{"type":"string"}}}}`)
	var names []string
	for _, f := range q.Fields {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "zeta,alpha,mid,beta,omega" {
		t.Errorf("field order = %s, want the document's", got)
	}
	if q.ToolCallID != "call-1" {
		t.Errorf("ToolCallID = %q, want the call that asked", q.ToolCallID)
	}
}

func TestCopilotFormKindsAndRequiredFlags(t *testing.T) {
	q := decodeForm(t, `{"message":"Fill in.","requestedSchema":{"type":"object","properties":{`+
		`"one":{"type":"string","enum":["a","b"]},`+
		`"many":{"type":"array","items":{"type":"string","enum":["x","y"]}},`+
		`"flag":{"type":"boolean"},"words":{"type":"string"},"count":{"type":"integer"},"ratio":{"type":"number"}}}}`)
	want := []struct {
		name    string
		kind    conversation.FieldKind
		integer bool
	}{
		{"one", conversation.FieldChoice, false}, {"many", conversation.FieldChoices, false}, {"flag", conversation.FieldBoolean, false},
		{"words", conversation.FieldText, false}, {"count", conversation.FieldNumber, true}, {"ratio", conversation.FieldNumber, false},
	}
	if len(q.Fields) != len(want) {
		t.Fatalf("fields = %+v", q.Fields)
	}
	for i, w := range want {
		f := q.Fields[i]
		if f.Name != w.name || f.Kind != w.kind || f.Integer != w.integer {
			t.Errorf("field %d = %+v, want %s %s integer=%v", i, f, w.name, w.kind, w.integer)
		}
		if !f.Required {
			t.Errorf("field %s is not required, but a schema with no required list needs every field", f.Name)
		}
	}
	listed := decodeForm(t, `{"message":"Fill in.","requestedSchema":{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"]}}`)
	if len(listed.Fields) != 2 || listed.Fields[0].Required || !listed.Fields[1].Required {
		t.Errorf("required flags = %v %v, want false true", listed.Fields[0].Required, listed.Fields[1].Required)
	}
}

func TestCopilotChoiceKeepsItsValueBesideItsLabelAndIsNotCut(t *testing.T) {
	var enum, oneOf []string
	for i := range 14 {
		v := strings.Repeat("v", 3) + string(rune('a'+i))
		enum = append(enum, `"`+v+`"`)
		oneOf = append(oneOf, `{"const":"`+v+`"}`)
	}
	long := strings.Repeat("L", 200)
	q := decodeForm(t, `{"message":"Fill in.","requestedSchema":{"type":"object","properties":{`+
		`"enumerated":{"type":"string","enum":[`+strings.Join(enum, ",")+`]},`+
		`"titled":{"type":"string","oneOf":[{"const":"raw-1","title":"`+long+`"},{"const":"raw-2"}]},`+
		`"many":{"type":"array","items":{"oneOf":[`+strings.Join(oneOf, ",")+`]}}}}}`)
	if len(q.Fields) != 3 {
		t.Fatalf("fields = %+v, want three", q.Fields)
	}
	if n := len(q.Fields[0].Choices); n != 14 {
		t.Errorf("an enum field has %d choices, want all 14 (the card's Options cap does not apply to a form's field)", n)
	}
	titled := q.Fields[1].Choices
	if len(titled) != 2 || titled[0].Value != "raw-1" || titled[0].Label != long || titled[1].Value != "raw-2" || titled[1].Label != "raw-2" {
		t.Errorf("titled choices = %+v, want raw values kept, the label cut by nothing and a missing title falling back to the const", titled)
	}
	if q.Fields[2].Kind != conversation.FieldChoices || len(q.Fields[2].Choices) != 14 {
		t.Errorf("a oneOf array = %+v, want several choices with 14 values", q.Fields[2])
	}
}

func TestCopilotOneFieldChoiceKeepsItsCappedOptions(t *testing.T) {
	q := decodeForm(t, `{"message":"Which?","requestedSchema":{"type":"object","properties":{"c":{"type":"string","oneOf":[{"const":"r","title":"Red"},{"const":"g","title":"Green"}]}}}}`)
	if len(q.Options) != 2 || q.Options[0].Label != "Red" || q.Options[1].Label != "Green" {
		t.Errorf("options = %+v, want today's titles", q.Options)
	}
	if len(q.Fields) != 1 || q.Fields[0].Kind != conversation.FieldChoice {
		t.Errorf("fields = %+v, want the same question as one choice field", q.Fields)
	}
}

func TestCopilotUnknownKindIsFlaggedWithItsFieldAndKind(t *testing.T) {
	q := decodeForm(t, `{"message":"Describe it.","requestedSchema":{"type":"object","properties":{"name":{"type":"string"},"target":{"type":"object"}}}}`)
	if len(q.Fields) != 2 || q.Fields[1].Kind != conversation.FieldUnknown {
		t.Fatalf("fields = %+v, want the object field unknown", q.Fields)
	}
	if !strings.Contains(q.Unanswerable, "target") || !strings.Contains(q.Unanswerable, "object") || strings.Contains(q.Unanswerable, "\n") {
		t.Errorf("unanswerable = %q, want one line naming the field target and its kind object", q.Unanswerable)
	}
}

func TestCopilotAskUserTheServerRefusedGetsNoUnanswerableFlag(t *testing.T) {
	items := readLines(t, askUserLine(t, "c", `{"message":"Pick","requestedSchema":"{\"properties\":{}}"}`)+
		`{"type":"tool.execution_complete","id":"e","timestamp":"2026-11-11T20:00:01.000Z","data":{"toolCallId":"c","success":false,"error":{"message":"Expected object, received string"}}}`+"\n")
	for _, it := range items {
		if it.Question != nil {
			t.Errorf("a refused ask_user became a question %+v; it is a failed tool call", it.Question)
		}
	}
}

// Every shape in the corpus is real-shaped. A line must decode to something the card can answer or say why it can't, so a new
// shape added to the file fails here until the decoder reads it or flags it.
func TestCopilotAskUserCorpusIsAnswerableOrFlagged(t *testing.T) {
	f, err := os.Open("testdata/copilot-ask-user-forms.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	kinds := map[conversation.FieldKind]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	lines := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines++
		q := decodeForm(t, line)
		unknown := ""
		for _, fd := range q.Fields {
			kinds[fd.Kind] = true
			if fd.Kind == conversation.FieldUnknown {
				unknown = fd.Name
			}
		}
		switch {
		case unknown != "":
			if !strings.Contains(q.Unanswerable, unknown) {
				t.Errorf("%s: unknown field %q is not named in unanswerable %q", line, unknown, q.Unanswerable)
			}
		case q.Unanswerable != "":
			t.Errorf("%s: a form of known kinds is flagged %q", line, q.Unanswerable)
		case len(q.Fields) == 0 && len(q.Options) == 0:
			t.Errorf("%s: decodes to no fields and no options, and is not flagged", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if lines < 10 {
		t.Fatalf("the corpus has %d shapes", lines)
	}
	for _, k := range []conversation.FieldKind{conversation.FieldChoice, conversation.FieldChoices, conversation.FieldBoolean, conversation.FieldText, conversation.FieldNumber, conversation.FieldUnknown} {
		if !kinds[k] {
			t.Errorf("the corpus has no %s field", k)
		}
	}
}

func TestCopilotAskUserTheDecoderCannotReadIsAQuestionFlaggedUnanswerable(t *testing.T) {
	for _, c := range []struct{ name, args, text string }{
		{"choices not strings", `{"question":"Pick one","choices":[1,2]}`, "Pick one"},
		{"choices not a list", `{"question":"Pick one","choices":"a"}`, "Pick one"},
		{"no message and no question", `{"choices":["a","b"]}`, ""},
		{"empty arguments object", `{}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := decodeForm(t, c.args)
			if q.Unanswerable == "" || !q.Pending {
				t.Errorf("question = %+v, want a pending question flagged unanswerable", q)
			}
			if c.text != "" && q.Text != c.text {
				t.Errorf("text = %q, want %q", q.Text, c.text)
			}
			if q.Text == "" {
				t.Error("the card has no text at all")
			}
		})
	}
}

func TestCopilotAskUserTheServerRefusedStaysAFailedToolCallEvenWhenUnreadable(t *testing.T) {
	start := askUserLine(t, "call-1", `{"choices":[1]}`)
	done := `{"type":"tool.execution_complete","id":"c-1","timestamp":"2026-11-11T20:00:01.000Z","data":{"toolCallId":"call-1","success":false,"error":{"message":"refused"}}}` + "\n"
	items := readLines(t, start+done)
	if len(items) != 1 || items[0].Tool == nil || !items[0].Tool.Error || items[0].Question != nil {
		t.Errorf("items = %+v, want one failed tool call", items)
	}
}

func TestCopilotUnknownFieldsListTheFirstFewAndCountTheRestWithEachNameCut(t *testing.T) {
	long := strings.Repeat("n", 500)
	var props []string
	for _, n := range []string{long, "b", "c", "d", "e", "f"} {
		props = append(props, `"`+n+`":{"type":"object"}`)
	}
	q := decodeForm(t, `{"message":"M","requestedSchema":{"properties":{`+strings.Join(props, ",")+`}}}`)
	if len(q.Unanswerable) > 600 || strings.Contains(q.Unanswerable, long) {
		t.Errorf("unanswerable is %d bytes and holds the whole name, want the names cut", len(q.Unanswerable))
	}
	if !strings.Contains(q.Unanswerable, `"b"`) || strings.Contains(q.Unanswerable, `"f"`) || !strings.Contains(q.Unanswerable, "3 more") {
		t.Errorf("unanswerable = %q, want the first three fields and a count of 3 more", q.Unanswerable)
	}
}

func formContent(t *testing.T, schema, body string) (map[string]any, error) {
	t.Helper()
	var vals map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &vals); err != nil {
		t.Fatal(err)
	}
	return conversation.FormContent(json.RawMessage(schema), vals, func(s string) string { return strings.Join(strings.Fields(s), " ") })
}

func TestFormContentSendsAListedChoiceValueUntouchedAndCleansOtherText(t *testing.T) {
	long := strings.Repeat("v", 600)
	schema := `{"properties":{"c":{"type":"string","enum":["a  b","line\none","` + long + `"]}}}`
	for _, v := range []string{"a  b", "line\none", long} {
		got, err := formContent(t, schema, `{"c":`+quote(v)+`}`)
		if err != nil || got["c"] != v {
			t.Errorf("listed %q: got %v, %v; want it sent untouched", v[:min(len(v), 10)], got["c"], err)
		}
	}
	got, err := formContent(t, schema, `{"c":"other   text"}`)
	if err != nil || got["c"] != "other text" {
		t.Errorf("Other text = %v, %v; want it cleaned", got["c"], err)
	}
	if _, err := formContent(t, schema, `{"c":`+quote(strings.Repeat("x", 501))+`}`); err == nil {
		t.Error("Other text over its cap was cut, not refused")
	}
}

func TestFormContentKeepsIntegersExactAndRefusesAnInexactOne(t *testing.T) {
	schema := `{"properties":{"n":{"type":"integer"}}}`
	if got, err := formContent(t, schema, `{"n":9007199254740993}`); err != nil || got["n"] != int64(9007199254740993) {
		t.Errorf("n = %v, %v; want 9007199254740993 exactly", got["n"], err)
	}
	if got, err := formContent(t, schema, `{"n":4.0}`); err != nil || got["n"] != int64(4) {
		t.Errorf("n = %v, %v; want 4", got["n"], err)
	}
	for _, bad := range []string{`1e300`, `1.5`, `99999999999999999999`} {
		if got, err := formContent(t, schema, `{"n":`+bad+`}`); err == nil {
			t.Errorf("n = %s sent as %v, want it refused", bad, got["n"])
		}
	}
	if got, err := formContent(t, `{"properties":{"n":{"type":"number"}}}`, `{"n":2.5}`); err != nil || fmt.Sprint(got["n"]) != "2.5" {
		t.Errorf("number = %v, %v; want 2.5", got["n"], err)
	}
}

func TestFormContentRefusesABlankRequiredChoiceAndOmitsABlankOptionalOne(t *testing.T) {
	req := `{"properties":{"c":{"type":"string","enum":["a","b"]}},"required":["c"]}`
	if _, err := formContent(t, req, `{"c":"   "}`); err == nil {
		t.Error("a blank required choice was accepted")
	}
	opt := `{"properties":{"c":{"type":"string","enum":["a","b"]}},"required":[]}`
	if got, err := formContent(t, opt, `{"c":""}`); err != nil || len(got) != 0 {
		t.Errorf("blank optional = %v, %v; want it left out", got, err)
	}
}

func TestFormContentCutsAnUnknownFieldNameInItsError(t *testing.T) {
	long := strings.Repeat("z", 500)
	_, err := formContent(t, `{"properties":{"c":{"type":"string"}}}`, `{"c":"x","`+long+`":"y"}`)
	if err == nil || len(err.Error()) > 200 {
		t.Errorf("err = %v, want a short error", err)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }
