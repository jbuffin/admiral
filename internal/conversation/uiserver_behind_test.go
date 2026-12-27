package conversation

import (
	"encoding/json"
	"testing"
)

func serverEvent(r *ServerReader, typ string, data map[string]any) {
	b, _ := json.Marshal(map[string]any{"method": "session.event", "params": map[string]any{"event": map[string]any{
		"type": typ, "id": typ, "timestamp": "2026-01-02T03:04:05.000Z", "data": data}}})
	r.Feed(b)
}

func ask(r *ServerReader, requestID, callID string) {
	serverEvent(r, "permission.requested", map[string]any{"requestId": requestID, "permissionRequest": map[string]any{"toolCallId": callID}})
}

func answered(r *ServerReader, requestID, result string) {
	serverEvent(r, "permission.completed", map[string]any{"requestId": requestID, "result": map[string]any{"kind": result}})
}

func finished(r *ServerReader, callID string) {
	serverEvent(r, "tool.execution_complete", map[string]any{"toolCallId": callID, "success": true})
}

func overtaken(r *ServerReader) string {
	_, id, ok := r.Overtaken()
	if !ok {
		return ""
	}
	return id
}

func TestAPromptIsOvertakenOnlyWhenSomethingFinishesBesideIt(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")
	ask(r, "req-2", "tc-2")
	if got := overtaken(r); got != "" {
		t.Fatalf("overtaken = %q with nothing finished", got)
	}

	answered(r, "req-1", "approved")
	first, id, _ := r.Overtaken()
	if id != "req-2" {
		t.Fatalf("overtaken = %q after the first prompt closed, want req-2", id)
	}
	finished(r, "tc-1")
	if again, _, _ := r.Overtaken(); again == first {
		t.Error("the call finishing gave no new mark, so a key typed between the two would hide the prompt")
	}

	answered(r, "req-2", "approved")
	ask(r, "req-3", "tc-3")
	if got := overtaken(r); got != "" {
		t.Errorf("overtaken = %q for a prompt asked after the last one closed", got)
	}
}

func TestAPromptAskedWhileAnApprovedCallStillRunsIsOvertakenWhenItFinishes(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")
	answered(r, "req-1", "approved")
	ask(r, "req-2", "tc-2")

	finished(r, "tc-1")

	if got := overtaken(r); got != "req-2" {
		t.Errorf("overtaken = %q, want req-2", got)
	}
}

func TestAFinishedCallClosesAPromptWhoseCompletionNeverCameAndRefusesNothing(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")

	finished(r, "tc-1")

	if r.PermissionPending() {
		t.Error("the prompt of a finished call is still open")
	}
	if terminal, denied := r.TerminalClosed(); !terminal || denied {
		t.Errorf("TerminalClosed = %v, %v, want answered there and not denied", terminal, denied)
	}
}

func TestAMissedCompletionLeavesNothingOvertaken(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")
	ask(r, "req-2", "tc-2")
	answered(r, "req-1", "approved")

	finished(r, "tc-2")

	if got := overtaken(r); got != "" || r.PermissionPending() {
		t.Errorf("overtaken = %q, pending %v after the second call finished", got, r.PermissionPending())
	}
}

func TestAnAbortedTurnLeavesNoPromptOpen(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")
	ask(r, "req-2", "tc-2")
	answered(r, "req-1", "approved")

	serverEvent(r, "abort", map[string]any{"reason": "user initiated"})

	if got := overtaken(r); got != "" || r.PermissionPending() {
		t.Errorf("overtaken = %q, pending %v after the abort", got, r.PermissionPending())
	}
	if terminal, denied := r.TerminalClosed(); !terminal || !denied {
		t.Errorf("TerminalClosed = %v, %v, want refused in the terminal", terminal, denied)
	}
}

func TestADroppedConnectionLeavesNothingOvertaken(t *testing.T) {
	r := NewServerReader(Options{})
	ask(r, "req-1", "tc-1")
	ask(r, "req-2", "tc-2")
	answered(r, "req-1", "approved")

	r.detach(&uiConn{done: make(chan struct{})})

	if got := overtaken(r); got != "" {
		t.Errorf("overtaken = %q with no connection", got)
	}
}
