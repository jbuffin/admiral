package conversation

// The prompts a Copilot --ui-server has open, and the one answer the engineer chose for one of them.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

type HandleKind string

const (
	HandleElicitation HandleKind = "elicitation"
	HandlePermission  HandleKind = "permission"
	HandleUserInput   HandleKind = "user_input"
)

// AnswerHandle is one open form, permission or question.
type AnswerHandle struct {
	Kind      HandleKind
	RequestID string
	// ToolCallID is empty when the server names no call, and the handle is then found by request only.
	ToolCallID      string
	Message         string          // a form's
	RequestedSchema json.RawMessage // a form's
	// A recovered permission has a PromptRequest only.
	PermissionRequest json.RawMessage
	PromptRequest     json.RawMessage
	ApprovalPolicy    json.RawMessage // whether the server lets a host approve it unasked
	Question          string          // a user input's, as are the two below
	Choices           []string
	AllowFreeform     bool
}

// HandleEnd is how a prompt closed, whoever answered it.
type HandleEnd struct {
	Kind        HandleKind
	RequestID   string
	ToolCallID  string
	Action      string          // a form's
	Content     json.RawMessage // a form's
	Result      json.RawMessage // a permission's
	Answer      string          // a user input's, as is WasFreeform
	WasFreeform bool
}

// Answer is one of the answers below; the zero value answers nothing. There is no way to build a decline,
// a cancel or an approval that outlives the one call.
type Answer struct {
	kind  HandleKind
	value map[string]any
}

// Value is what the answer sends as its result.
func (a Answer) Value() map[string]any { return a.value }

func AcceptElicitation(content map[string]any) Answer {
	return Answer{HandleElicitation, map[string]any{"action": "accept", "content": content}}
}

func ApproveOnce() Answer {
	return Answer{HandlePermission, map[string]any{"kind": "approve-once"}}
}

// Reject refuses a permission; feedback, when not empty, goes to the agent.
func Reject(feedback string) Answer {
	v := map[string]any{"kind": "reject"}
	if feedback != "" {
		v["feedback"] = feedback
	}
	return Answer{HandlePermission, v}
}

func UserInputAnswer(answer string, wasFreeform bool) Answer {
	return Answer{HandleUserInput, map[string]any{"answer": answer, "wasFreeform": wasFreeform}}
}

type AnswerStatus int

const (
	Answered AnswerStatus = iota + 1
	LostRace              // someone else answered first
	CannotAnswer
)

type AnswerOutcome struct {
	Status AnswerStatus
	Reason string // why it cannot
	// Closed: the prompt had already ended, so someone else answered it.
	Closed bool
	// Unsure: the answer may have reached the server, so sending it again by another way could answer twice.
	Unsure bool
}

func cannot(reason string) AnswerOutcome { return AnswerOutcome{Status: CannotAnswer, Reason: reason} }

func unsure(reason string) AnswerOutcome {
	return AnswerOutcome{Status: CannotAnswer, Reason: reason, Unsure: true}
}

var answerCalls = map[HandleKind]struct{ method, field string }{
	HandleElicitation: {"session.ui.handlePendingElicitation", "result"},
	HandlePermission:  {"session.permissions.handlePendingPermissionRequest", "result"},
	HandleUserInput:   {"session.ui.handlePendingUserInput", "response"},
}

// Answer sends a to the open request and waits for the server's reply. Events keep reaching the reader
// meanwhile. It cannot answer unless the connection passed its ownership check.
func (r *ServerReader) Answer(ctx context.Context, requestID string, a Answer) AnswerOutcome {
	r.mu.Lock()
	if r.answering == nil {
		r.answering, r.ours = map[string]bool{}, map[string]bool{}
	}
	r.answering[requestID] = true
	r.mu.Unlock()
	out := r.answer(ctx, requestID, a)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.answering, requestID)
	// A permission the reader saw end was settled by someone else, whatever the failed answer says.
	if _, ended := r.ends[requestID]; ended && a.kind == HandlePermission && out.Status == CannotAnswer {
		out = AnswerOutcome{Status: LostRace, Closed: out.Closed}
	}
	if out.Status == Answered {
		if len(r.ours) >= maxPending {
			clear(r.ours)
		}
		r.ours[requestID] = true
	}
	r.signal()
	return out
}

func (r *ServerReader) answer(ctx context.Context, requestID string, a Answer) AnswerOutcome {
	r.mu.Lock()
	c := r.conn
	h, open := r.handles[requestID]
	_, ended := r.ends[requestID]
	r.mu.Unlock()
	switch {
	case c == nil:
		return cannot("no checked connection to the ship's server")
	case !open:
		// A permission's keys would answer whichever prompt is in front now.
		if a.kind == HandlePermission && !ended {
			return unsure("no open prompt for this request")
		}
		out := cannot("no open prompt for this request")
		out.Closed = ended
		return out
	case a.kind != h.Kind:
		return cannot("the answer does not fit the prompt")
	}
	call := answerCalls[h.Kind]
	id, reply := c.expect()
	defer c.forget(id)
	params := map[string]any{"sessionId": c.session, "requestId": requestID, call.field: a.value}
	if err := c.send(id, call.method, params, handshakeWait); err != nil {
		return unsure(err.Error()) // a failed write may still have reached the server
	}
	select {
	case m := <-reply:
		return outcomeOf(m)
	case <-c.done:
		// A reply read before the drop still counts.
		select {
		case m := <-reply:
			return outcomeOf(m)
		default:
			return unsure("the connection to the ship's server dropped")
		}
	case <-ctx.Done():
		return unsure("no reply from the ship's server: " + ctx.Err().Error())
	}
}

func outcomeOf(m rpcReply) AnswerOutcome {
	if m.failed() {
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(m.Error, &e) != nil || e.Message == "" {
			return cannot(string(m.Error))
		}
		return cannot(e.Message)
	}
	var res struct {
		Success *bool `json:"success"`
	}
	switch {
	case json.Unmarshal(m.Result, &res) != nil || res.Success == nil:
		return unsure("the server's reply does not say whether it took the answer")
	case *res.Success:
		return AnswerOutcome{Status: Answered}
	}
	return AnswerOutcome{Status: LostRace}
}

// Handle is the open handle of a tool call.
func (r *ServerReader) Handle(toolCallID string) (AnswerHandle, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handleOf(toolCallID)
}

// handleOf is Handle with r.mu held.
func (r *ServerReader) handleOf(toolCallID string) (AnswerHandle, bool) {
	return r.handle(r.handleCalls[toolCallID])
}

// handle hides the prompts of a server nobody can judge; they are still tracked, as open ones hold keys back. r.mu is held.
func (r *ServerReader) handle(requestID string) (AnswerHandle, bool) {
	if r.unjudged {
		return AnswerHandle{}, false
	}
	h, ok := r.handles[requestID]
	return h, ok
}

// FormCalls names the tool calls whose form is open, so a change in it says a card's answer channel came or went.
func (r *ServerReader) FormCalls() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unjudged {
		return ""
	}
	var calls []string
	for _, h := range r.handles {
		if h.Kind == HandleElicitation {
			calls = append(calls, h.ToolCallID+"/"+h.RequestID)
		}
	}
	slices.Sort(calls)
	return strings.Join(calls, ",")
}

func (r *ServerReader) HandleByRequest(requestID string) (AnswerHandle, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handle(requestID)
}

// Ended is how a tool call's prompt closed.
func (r *ServerReader) Ended(toolCallID string) (HandleEnd, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.ends[r.endCalls[toolCallID]]
	return e, ok
}

func (r *ServerReader) EndedByRequest(requestID string) (HandleEnd, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.ends[requestID]
	return e, ok
}

// promptData is the fields of a prompt's events, and of a recovered request.
type promptData struct {
	RequestID         string          `json:"requestId"`
	ToolCallID        string          `json:"toolCallId"`
	Mode              string          `json:"mode"`
	Message           string          `json:"message"`
	RequestedSchema   json.RawMessage `json:"requestedSchema"`
	ResolvedByHook    bool            `json:"resolvedByHook"`
	PermissionRequest json.RawMessage `json:"permissionRequest"`
	PromptRequest     json.RawMessage `json:"promptRequest"`
	ApprovalPolicy    json.RawMessage `json:"approvalPolicy"`
	Question          string          `json:"question"`
	Choices           []string        `json:"choices"`
	AllowFreeform     bool            `json:"allowFreeform"`
	Action            string          `json:"action"`
	Content           json.RawMessage `json:"content"`
	Result            json.RawMessage `json:"result"`
	Answer            string          `json:"answer"`
	WasFreeform       bool            `json:"wasFreeform"`
}

// promptEvent opens or closes a handle. r.mu is held.
func (r *ServerReader) promptEvent(typ string, raw json.RawMessage) {
	var kind HandleKind
	closes := false
	switch typ {
	case "exit_plan_mode.requested", "auto_mode_switch.requested", "auto_mode_recovery_consent.requested",
		"session_limits_exhausted.requested", "sampling.requested":
		r.dialogEvent(raw, true)
		return
	case "exit_plan_mode.completed", "auto_mode_switch.completed", "auto_mode_recovery_consent.completed",
		"session_limits_exhausted.completed", "sampling.completed":
		r.dialogEvent(raw, false)
		return
	case "elicitation.requested":
		kind = HandleElicitation
	case "permission.requested":
		kind = HandlePermission
	case "user_input.requested":
		kind = HandleUserInput
	case "elicitation.completed":
		kind, closes = HandleElicitation, true
	case "permission.completed":
		kind, closes = HandlePermission, true
	case "user_input.completed":
		kind, closes = HandleUserInput, true
	default:
		return
	}
	var d promptData
	if json.Unmarshal(raw, &d) != nil || d.RequestID == "" {
		return
	}
	if closes {
		r.closeHandle(kind, d)
		r.signal()
		return
	}
	if d.ResolvedByHook {
		return
	}
	if kind == HandlePermission {
		var req, prompt struct {
			ToolCallID string `json:"toolCallId"`
		}
		_ = json.Unmarshal(d.PermissionRequest, &req)
		_ = json.Unmarshal(d.PromptRequest, &prompt)
		d.ToolCallID = req.ToolCallID
		if d.ToolCallID == "" {
			d.ToolCallID = prompt.ToolCallID
		}
	}
	r.openHandle(kind, d)
	if kind == HandlePermission && !r.unjudged {
		if len(r.asked) >= maxPending {
			r.asked = nil
		}
		r.asked = append(r.asked, d.RequestID)
		r.signal()
	}
}

func (r *ServerReader) openHandle(kind HandleKind, d promptData) {
	// An absent mode is a form; a URL is opened, not answered.
	if kind == HandleElicitation && d.Mode != "" && d.Mode != "form" {
		r.dialog(d.RequestID, true)
		return
	}
	if len(r.handles) >= maxPending {
		r.dropHandles()
	}
	if r.handles == nil {
		r.handles, r.handleCalls = map[string]AnswerHandle{}, map[string]string{}
	}
	r.handlesMoved = true
	r.handles[d.RequestID] = AnswerHandle{Kind: kind, RequestID: d.RequestID, ToolCallID: d.ToolCallID,
		Message: d.Message, RequestedSchema: d.RequestedSchema,
		PermissionRequest: d.PermissionRequest, PromptRequest: d.PromptRequest, ApprovalPolicy: d.ApprovalPolicy,
		Question: d.Question, Choices: d.Choices, AllowFreeform: d.AllowFreeform}
	if d.ToolCallID != "" {
		r.handleCalls[d.ToolCallID] = d.RequestID
	}
}

func (r *ServerReader) closeHandle(kind HandleKind, d promptData) {
	r.handlesMoved = true
	if _, ok := r.dialogs[d.RequestID]; ok {
		r.dialog(d.RequestID, false)
	}
	if h, ok := r.handles[d.RequestID]; ok {
		// Only a prompt that was open can have been answered in the terminal: a completion for one never seen settles nothing here.
		if kind == HandlePermission && !r.unjudged {
			if len(r.closed) >= maxPending {
				r.closed = nil
			}
			r.closed = append(r.closed, d.RequestID)
		}
		if d.ToolCallID == "" {
			d.ToolCallID = h.ToolCallID
		}
		delete(r.handles, d.RequestID)
		if r.handleCalls[h.ToolCallID] == d.RequestID {
			delete(r.handleCalls, h.ToolCallID)
		}
		if kind == HandlePermission {
			r.overtake()
			r.forgetOvertaken()
		}
	}
	if r.ends == nil || len(r.ends) >= maxPending {
		r.ends, r.endCalls = map[string]HandleEnd{}, map[string]string{}
	}
	r.ends[d.RequestID] = HandleEnd{Kind: kind, RequestID: d.RequestID, ToolCallID: d.ToolCallID,
		Action: d.Action, Content: d.Content, Result: d.Result, Answer: d.Answer, WasFreeform: d.WasFreeform}
	if d.ToolCallID != "" {
		r.endCalls[d.ToolCallID] = d.RequestID
	}
}

func (r *ServerReader) dropHandles() {
	r.handlesMoved = true
	clear(r.handles)
	clear(r.handleCalls)
	clear(r.dialogs)
	r.overtaken = 0
}

// dialog records a prompt Admiral has no way to answer. A closed one is kept, so an older pending list cannot reopen it.
func (r *ServerReader) dialog(requestID string, open bool) {
	if r.dialogs == nil || len(r.dialogs) >= maxPending {
		r.dialogs = map[string]bool{}
	}
	r.dialogs[requestID] = open
}

func (r *ServerReader) dialogEvent(raw json.RawMessage, open bool) {
	var d promptData
	if json.Unmarshal(raw, &d) == nil && d.RequestID != "" {
		r.dialog(d.RequestID, open)
	}
}

// PromptOpen is whether any prompt is open in the terminal, whether or not Admiral could answer it.
func (r *ServerReader) PromptOpen() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, open := range r.dialogs {
		if open {
			return true
		}
	}
	return len(r.handles) > 0
}

type pendingPrompt struct {
	RequestID string          `json:"requestId"`
	Request   json.RawMessage `json:"request"`
}

// recovered opens handles for what was asked before this client attached; the server replays no event for it.
func (r *ServerReader) recovered(result json.RawMessage) {
	var res struct {
		Elicitations []pendingPrompt `json:"pendingElicitationRequests"`
		UserInputs   []pendingPrompt `json:"pendingUserInputRequests"`
		Permissions  []pendingPrompt `json:"items"`
		Plans        []pendingPrompt `json:"pendingExitPlanModeRequests"`
	}
	if json.Unmarshal(result, &res) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range res.Plans {
		if _, seen := r.dialogs[p.RequestID]; !seen && p.RequestID != "" {
			r.dialog(p.RequestID, true)
		}
	}
	for kind, list := range map[HandleKind][]pendingPrompt{
		HandleElicitation: res.Elicitations, HandleUserInput: res.UserInputs, HandlePermission: res.Permissions,
	} {
		for _, p := range list {
			var d promptData
			if p.RequestID == "" || json.Unmarshal(p.Request, &d) != nil {
				continue
			}
			// An event already read says more than the list, which may be older than it.
			if _, open := r.handles[p.RequestID]; open {
				continue
			}
			if _, closed := r.ends[p.RequestID]; closed {
				continue
			}
			d.RequestID = p.RequestID
			if kind == HandlePermission {
				d.PromptRequest = p.Request
			}
			r.openHandle(kind, d)
		}
	}
}
