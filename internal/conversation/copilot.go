package conversation

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// decoder turns one transcript line into items.
type decoder interface {
	line(raw []byte) (out []emission, ok bool)
}

func newDecoder(o Options) decoder {
	switch o.Harness {
	case "copilot":
		return newCopilotDecoder(o.MaxOutput)
	case "codex":
		return newCodexDecoder(o.MaxOutput)
	}
	return newClaudeDecoder(o.MaxOutput)
}

type copilotLine struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	AgentID   string          `json:"agentId"` // set on a subagent's line
	Data      json.RawMessage `json:"data"`
}

type copilotData struct {
	Content          string          `json:"content"`
	Source           string          `json:"source"`
	AgentTaskID      string          `json:"agentTaskId"`
	ParentToolCallID string          `json:"parentToolCallId"`
	ToolCallID       string          `json:"toolCallId"`
	MessageID        string          `json:"messageId"`
	DeltaContent     string          `json:"deltaContent"`
	ToolName         string          `json:"toolName"`
	Arguments        json.RawMessage `json:"arguments"`
	ToolRequests     []struct{}      `json:"toolRequests"`
	Success          *bool           `json:"success"`
	Result           struct {
		Content string `json:"content"`
	} `json:"result"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

type copilotCall struct {
	agent    string
	id       string
	question bool
	summary  string
}

// copilotDecoder reads a Copilot session's events.jsonl. It allowlists the types it maps, so the
// model.* lines that repeat assistant text, hook lines and usage lines never show.
type copilotDecoder struct {
	maxOutput int
	calls     map[string]copilotCall
	turnStart time.Time // of the typed prompt the open turn answers; zero when no turn is open
	lastTools bool      // the latest top-level model call asked for tools, so the turn goes on
	sandboxed bool
	// sandboxedAt is when the latest sandboxed call was written; zero once a call runs outside.
	sandboxedAt time.Time
	asking      []asked // the permission prompts not yet completed, oldest first
	missed      bool    // a prompt could be open that asking does not hold
	mark        int64
	ended       int64
	refused     bool
	aborted     int64
	went        bool
	question    string // the ask_user call still waiting
	asker       string // the subagent that asked it, "" for the lead
	questionAt  int64
	moved       int64    // when the lead last did anything
	asks        Question // what the ask_user call asked, zero when its arguments can't be read
	answered    int64
	// settlers are the resume and rewind lines met, stale the ones met before the file was last rewritten.
	settlers, stale map[string]bool
}

func newCopilotDecoder(maxOutput int) *copilotDecoder {
	if maxOutput <= 0 {
		maxOutput = DefaultMaxOutput
	}
	return &copilotDecoder{maxOutput: maxOutput, calls: map[string]copilotCall{}, settlers: map[string]bool{}}
}

// readSandbox is apart from copilotData, so telemetry of another shape cannot drop the tool's result.
func (d *copilotDecoder) readSandbox(data json.RawMessage, written string) {
	var t struct {
		ToolTelemetry struct {
			Properties struct {
				SandboxApplied string `json:"sandboxApplied"`
			} `json:"properties"`
		} `json:"toolTelemetry"`
	}
	_ = json.Unmarshal(data, &t)
	switch t.ToolTelemetry.Properties.SandboxApplied {
	case "true":
		d.sandboxed = true
		d.sandboxedAt, _ = time.Parse(time.RFC3339Nano, written)
	case "false":
		d.sandboxed, d.sandboxedAt = false, time.Time{}
	}
}

func (d *copilotDecoder) line(raw []byte) ([]emission, bool) {
	var l copilotLine
	if json.Unmarshal(raw, &l) != nil {
		d.missed = true
		return nil, false
	}
	if l.Type == "" {
		d.missed = true
		return nil, true
	}
	// Ahead of the checks below: a request those drop would read as no prompt.
	if l.Type == "permission.requested" || l.Type == "permission.completed" {
		return d.permission(l), true
	}
	if l.ID == "" {
		return nil, true
	}
	if l.Type == "tool.execution_complete" {
		d.readSandbox(l.Data, l.Timestamp)
	}
	var data copilotData
	if json.Unmarshal(l.Data, &data) != nil || data.ParentToolCallID != "" {
		return nil, true // a subagent's work folds into its parent's tool call
	}
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	item := func(it Item) []emission {
		it.ID, it.At = l.ID, l.Timestamp
		if it.Kind == KindAssistant && data.MessageID != "" {
			it.ID = data.MessageID // the server's deltas carry only this id, so live text and the file's item are one item
		}
		return []emission{{Item: it}}
	}
	switch l.Type {
	case "user.message", "assistant.turn_start", "assistant.message", "tool.execution_start", "tool.execution_complete", "session.resume":
		if l.AgentID == "" {
			d.moved = unixMilli(l.Timestamp)
		}
	}
	switch l.Type {
	case "user.message":
		text := strings.TrimSpace(data.Content)
		if data.Source != "" || data.AgentTaskID != "" || text == "" {
			return nil, true // the memory and agent lines are not the engineer's words
		}
		d.turnStart, d.lastTools = at, true
		d.goesOn()
		d.question, d.questionAt = "", 0
		return item(Item{Kind: KindUser, Text: cutTo(text, maxText, "…")}), true
	case "system.notification":
		if text := strings.TrimSpace(data.Content); text != "" {
			return item(Item{Kind: KindNotice, Text: cutTo(text, maxText, "…"), Meta: true}), true
		}
	case "session.compaction_complete":
		return item(Item{Kind: KindCompaction}), true
	case "assistant.turn_start":
		if l.AgentID == "" {
			d.goesOn()
		}
	case "assistant.message":
		if l.AgentID == "" {
			d.goesOn()
		}
		d.lastTools = len(data.ToolRequests) > 0
		if text := strings.TrimSpace(data.Content); text != "" {
			return item(Item{Kind: KindAssistant, Text: cutTo(text, maxText, "…")}), true
		}
	case "assistant.turn_end":
		if !d.lastTools {
			return d.endTurn(l, at), true
		}
	case "session.start":
		d.forget()
	case "session.resume":
		d.forget() // a prompt a killed Copilot left open is gone, so none can have been missed either
		if d.settles(l.ID) {
			d.missed = false
		}
	case "session.info":
		if isRewind(l.Data) { // /undo cuts the file back to a point where nothing is open
			d.forget()
			if d.settles(l.ID) {
				d.missed, d.aborted = false, unixMilli(l.Timestamp)
			}
		}
	case "session.shutdown":
		d.forget()
		return d.endTurn(l, at), true
	case "abort", "session.error":
		return d.abort(l, at), true
	case "tool.execution_start":
		if l.AgentID == "" {
			d.goesOn()
		}
		return d.toolStart(l, data, item), true
	case "human_response.recorded":
		d.answer(data.ToolCallID, l.Timestamp)
	case "tool.execution_complete":
		d.answer(data.ToolCallID, l.Timestamp)
		d.settle(l.Timestamp, false, func(a asked) bool { return a.call == data.ToolCallID })
		d.finished(l.ID)
		return d.toolComplete(data), true
	}
	return nil, true
}

func (d *copilotDecoder) endTurn(l copilotLine, at time.Time) []emission {
	if d.turnStart.IsZero() {
		return nil
	}
	var dur time.Duration
	if !at.IsZero() && at.After(d.turnStart) {
		dur = at.Sub(d.turnStart)
	}
	d.turnStart = time.Time{}
	return []emission{{Item: Item{ID: l.ID, At: l.Timestamp, Kind: KindTurnEnd, Duration: dur}}}
}

// abort ends the open turn, which Copilot records no turn end for, and settles the calls it left running.
// The main agent's abort leaves a subagent's prompt on screen.
func (d *copilotDecoder) abort(l copilotLine, at time.Time) []emission {
	if l.AgentID == "" || l.AgentID == d.asker {
		d.question, d.questionAt = "", 0
	}
	// A subagent's abort ends the turn only when the lead runs no call and asks nothing of its own.
	ends := l.AgentID == "" || !d.leadRunning() && (d.question == "" || d.asker != "")
	d.settle(l.Timestamp, true, func(a asked) bool {
		if l.AgentID == "" {
			return !a.subagent
		}
		return a.agent == l.AgentID
	})
	d.finished(l.ID)
	var out []emission
	if ends {
		out = d.endTurn(l, at)
		d.aborted, d.went = unixMilli(l.Timestamp), false
	}
	var open []copilotCall
	for id, c := range d.calls {
		if !c.question && !slices.ContainsFunc(d.asking, func(a asked) bool { return a.call == id }) {
			open = append(open, c)
			delete(d.calls, id)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].id < open[j].id })
	for _, c := range open {
		out = append(out, emission{Update: true, Item: Item{ID: c.id, Tool: &ToolCall{Done: true}}})
	}
	return out
}

func (d *copilotDecoder) leadRunning() bool {
	for _, c := range d.calls {
		if !c.question && c.agent == "" {
			return true
		}
	}
	return false
}

func (d *copilotDecoder) toolStart(l copilotLine, data copilotData, item func(Item) []emission) []emission {
	if data.ToolCallID == "" || data.ToolName == "" {
		return nil
	}
	if len(d.calls) >= maxPending {
		d.calls = map[string]copilotCall{}
	}
	if data.ToolName == "ask_user" {
		d.question, d.questionAt, d.asker = data.ToolCallID, unixMilli(l.Timestamp), l.AgentID
		q, ok := copilotQuestion(data.Arguments)
		d.asks = q
		if ok {
			q.Pending, q.ToolCallID = true, data.ToolCallID
			if q.Unanswerable != "" {
				LogUnanswerable(data.ToolCallID, q.Unanswerable)
			}
			d.calls[data.ToolCallID] = copilotCall{id: l.ID, question: true}
			return item(Item{Kind: KindQuestion, Question: &q})
		}
	}
	sum := summary(data.Arguments)
	d.calls[data.ToolCallID] = copilotCall{id: l.ID, summary: sum, agent: l.AgentID}
	return item(Item{Kind: KindToolCall, Tool: &ToolCall{
		Name:    cutTo(data.ToolName, maxToolName, "…"),
		Summary: sum,
		Input:   copilotInput(data.ToolName, data.Arguments),
		CallID:  data.ToolCallID,
	}})
}

type copilotPermission struct {
	RequestID      string `json:"requestId"`
	ToolCallID     string `json:"toolCallId"`
	ResolvedByHook bool   `json:"resolvedByHook"`
	Result         struct {
		Kind string `json:"kind"`
	} `json:"result"`
	Req struct {
		ToolCallID  string `json:"toolCallId"`
		FullCommand string `json:"fullCommandText"`
		FileName    string `json:"fileName"`
		Path        string `json:"path"`
		URL         string `json:"url"`
	} `json:"permissionRequest"`
}

func readPermission(data []byte) (p copilotPermission, ok bool) {
	return p, json.Unmarshal(data, &p) == nil
}

// permission marks the call a permission prompt is open for, so a card names it and shows what allowing approves.
func (d *copilotDecoder) permission(l copilotLine) []emission {
	var data struct {
		ParentToolCallID string `json:"parentToolCallId"`
	}
	_ = json.Unmarshal(l.Data, &data)
	nested := data.ParentToolCallID != ""
	id, ok := d.track(l, nested)
	if l.Type == "permission.completed" {
		d.finished(l.ID)
	}
	p, read := readPermission(l.Data)
	if !ok || !read {
		return nil
	}
	c, ok := d.calls[id]
	if !ok || c.question {
		return nil
	}
	if l.Type == "permission.completed" {
		return []emission{{Update: true, Item: Item{ID: c.id, Tool: &ToolCall{Live: true}}}}
	}
	input := p.Req.FullCommand
	for _, alt := range []string{p.Req.FileName, p.Req.URL, p.Req.Path} {
		if input == "" {
			input = alt
		}
	}
	return []emission{{Update: true, Item: Item{ID: c.id, Tool: &ToolCall{Live: true, Approving: true,
		Input: cutTo(input, maxToolInput, "\n… cut"), Summary: c.summary}}}}
}

// toolComplete drops a result whose start was not seen, as when a read began mid-file.
func (d *copilotDecoder) toolComplete(data copilotData) []emission {
	c, ok := d.calls[data.ToolCallID]
	if !ok {
		return nil
	}
	delete(d.calls, data.ToolCallID)
	out := strings.TrimSpace(data.Result.Content)
	if out == "" {
		out = strings.TrimSpace(data.Error.Message)
	}
	failed := data.Success != nil && !*data.Success
	if c.question && failed {
		// Copilot refused the call and showed no form, so it is a failed tool call, not an answered question.
		return []emission{{Item: Item{ID: c.id, Kind: KindToolCall, Tool: &ToolCall{
			Name: "ask_user", Summary: c.summary, Output: cutTo(out, d.maxOutput, "… [output cut]"), Error: true, Done: true,
		}}}}
	}
	if c.question {
		answer := strings.TrimSpace(strings.TrimPrefix(out, "User responded:"))
		return []emission{{Update: true, Item: Item{ID: c.id, Question: &Question{Answer: cutTo(answer, maxText, "…")}}}}
	}
	return []emission{{Update: true, Item: Item{ID: c.id, Tool: &ToolCall{
		Output: cutTo(out, d.maxOutput, "… [output cut]"), Error: data.Success != nil && !*data.Success, Done: true,
	}}}}
}

// copilotQuestion reads ask_user's arguments in both shapes: {message, requestedSchema} and {question, choices}.
// Arguments it can't read still make a question, flagged unanswerable, so the card isn't a silent tool call.
func copilotQuestion(args json.RawMessage) (Question, bool) {
	var in map[string]json.RawMessage
	if json.Unmarshal(args, &in) != nil || in == nil {
		return Question{}, false
	}
	// Copilot refuses a schema that is not an object and shows no form, so the call stays a tool call. The tool.execution_start copy has no "type":"object", so this is judged by JSON kind.
	schema := bytes.TrimSpace(in["requestedSchema"])
	if len(schema) > 0 && schema[0] != '{' && string(schema) != "null" {
		return Question{}, false
	}
	var message, question string
	_ = json.Unmarshal(in["message"], &message)
	_ = json.Unmarshal(in["question"], &question)
	var choices []string
	choicesOK := len(in["choices"]) == 0 || string(in["choices"]) == "null" || json.Unmarshal(in["choices"], &choices) == nil
	text := cmp.Or(message, question)
	q := Question{Text: cutTo(cmp.Or(text, "(Copilot asked a question Admiral can't read)"), maxQuestionLen, "…")}
	labels := choices
	fields, unknown := formFields(schema)
	q.Fields = fields
	if len(fields) == 1 && fields[0].Kind == FieldChoice {
		labels = nil
		for _, c := range fields[0].Choices {
			labels = append(labels, c.Label)
		}
	}
	for _, label := range labels {
		if len(q.Options) == maxOptions {
			break
		}
		q.Options = append(q.Options, Option{Label: cutTo(label, maxLabel, "…")})
	}
	switch {
	case text == "":
		q.Unanswerable = noAnswer("the question has no text to show")
	case !choicesOK:
		q.Unanswerable = noAnswer("its choices are not a list of strings")
	case len(unknown) > 0:
		q.Unanswerable = noAnswer(listUnknown(unknown))
	case len(fields) == 0 && len(q.Options) == 0:
		q.Unanswerable = noAnswer("the question offers no choices or fields to fill in")
	}
	return q, true
}

// listUnknown names the first few fields the card can't fill in, and counts the rest.
func listUnknown(unknown []string) string {
	const shown = 3
	if len(unknown) <= shown {
		return strings.Join(unknown, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(unknown[:shown], ", "), len(unknown)-shown)
}

// copilotInput is what allowing the call approves: a shell command in full, or a file's path.
func copilotInput(name string, args json.RawMessage) string {
	key := "path"
	switch name {
	case "bash", "powershell":
		key = "command"
	case "edit", "create", "view":
	default:
		return ""
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(args, &in) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(in[key], &s) != nil {
		return ""
	}
	return cutTo(s, maxToolInput, "\n… cut")
}
