package shipconv

import (
	"context"
	"net/http"
	"os/exec"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// hookWorking is the write the postToolUse hook makes once the first prompt's tool has run.
func (e *endpointShip) hookWorking() {
	e.t().Helper()
	var args []string
	for _, o := range sessionhost.StateOptions("", false, "working") {
		if o.Unset {
			args = append(args, "set-option", "-p", "-u", "-t", e.pane, "@admiral-"+o.Name, ";")
		} else {
			args = append(args, "set-option", "-p", "-t", e.pane, "@admiral-"+o.Name, o.Value, ";")
		}
	}
	if out, err := exec.Command(e.tmux, append([]string{"-S", e.sock}, args[:len(args)-1]...)...).CombinedOutput(); err != nil {
		e.t().Fatalf("the hook's write: %v: %s", err, out)
	}
}

// promptTwoPrompts is a running ship service stopped on two permission prompts, the second unanswered.
func promptTwoPrompts(t *testing.T) *endpointShip {
	t.Helper()
	e := openEndpointShip(t)
	e.f.svc.TerminalAnswered = e.svc.TerminalAnswered // as main wires it, before any completion is sent
	tmuxtest.Go(t, e.svc.Run)
	appendTo(t, e.path, toolStartLine("ev-2", "tc-2"))
	e.peer.permissionEvent("permission.requested", "req-2", "tc-2")
	e.sub.answerableID()
	return e
}

func (e *endpointShip) wantStopAgain() {
	e.t().Helper()
	eventually(e.t(), "the second prompt to put the ship back to needs you", func() bool {
		return e.option("state") == "needs_you" && e.option("reason") == permissionReason
	})
}

func TestASecondPermissionPromptStillNeedsYouAfterTheFirstIsAllowedAndItsToolHookRuns(t *testing.T) {
	e := promptTwoPrompts(t)
	res := e.post("allow")
	e.peer.send(replyTo(e.serverSaw(), map[string]any{"success": true}))
	wantEndpoint(t, e.reply(res), map[string]any{"answered": true, "sent": "server"})
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.settle(e.sub, "completed")

	e.hookWorking()

	e.wantStopAgain()
}

func TestASecondPermissionPromptStillNeedsYouAfterTheFirstIsAnsweredInTheTerminalAndItsToolHookRuns(t *testing.T) {
	e := promptTwoPrompts(t)
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.settle(e.sub, "completed")

	e.hookWorking()

	e.wantStopAgain()
}

func TestAKeysAnswerWithASecondPromptOpenKeepsTheStop(t *testing.T) {
	for _, choice := range []string{"allow", "deny"} {
		t.Run(choice, func(t *testing.T) {
			e := promptTwoPrompts(t)
			res := e.post(choice)
			call := e.serverSaw()
			e.peer.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "error": map[string]any{"code": -32601, "message": "no such method"}})

			if got := e.reply(res); got.code != http.StatusOK || got.body["sent"] != "keys" {
				t.Fatalf("reply = %d %v, want the answer sent as keys", got.code, got.body)
			}
			if state, reason := e.option("state"), e.option("reason"); state != "needs_you" || reason != permissionReason {
				t.Errorf("pane = %s %s, want the second prompt's stop", state, reason)
			}
			if choice == "allow" {
				return
			}
			// Copilot cancels the other prompt of a reject.
			for id, result := range map[string]string{"req-1": "denied-interactively-by-user", "req-2": "cancelled"} {
				e.peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
					"type": "permission.completed", "id": "done-" + id, "timestamp": "2026-01-02T03:04:09.000Z",
					"data": map[string]any{"requestId": id, "result": map[string]any{"kind": result}}}}})
			}
			eventually(t, "the ship to sit at its prompt", func() bool { return e.option("state") == "needs_you" && e.option("reason") == "stop" })
		})
	}
}

func TestAStopRestoredForASecondPromptClearsWhenThatPromptIsAnswered(t *testing.T) {
	e := promptTwoPrompts(t)
	e.svc.Host.SyncSession(context.Background(), "pilot")
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.settle(e.sub, "completed")
	e.hookWorking()
	e.wantStopAgain()

	// Its completion is missed: the call finishing is all the server says.
	e.peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
		"type": "tool.execution_complete", "id": "ev-3", "timestamp": "2026-01-02T03:04:09.000Z", "data": map[string]any{"toolCallId": "tc-2", "success": true}}}})

	eventually(t, "the stop to clear", func() bool { return e.option("state") == "working" })
}

// A reject cancels both prompts and runs no hook; no key passes through Admiral, as in a terminal attached outside it.
func TestRejectingTheFirstPromptInTheTerminalEndsAtTheHarnessPrompt(t *testing.T) {
	e := promptTwoPrompts(t)
	for i, result := range []string{"denied-interactively-by-user", "cancelled"} {
		e.peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
			"type": "permission.completed", "id": "done-" + result, "timestamp": "2026-01-02T03:04:09.000Z",
			"data": map[string]any{"requestId": []string{"req-1", "req-2"}[i], "result": map[string]any{"kind": result}}}}})
	}

	eventually(t, "the ship to sit at its prompt", func() bool { return e.option("state") == "needs_you" && e.option("reason") == "stop" })
}

func TestASecondPromptReadAgainAfterADroppedConnectionNeedsYou(t *testing.T) {
	e := promptTwoPrompts(t)
	e.peer.c.Close()
	peer, ok := e.srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("the dropped connection was not dialed again")
	}

	e.hookWorking() // the first prompt's, answered while nothing could be read
	peer.attach()
	peer.recoverWith([]map[string]any{{"requestId": "req-2", "request": map[string]any{"kind": "commands", "toolCallId": "tc-2"}}})

	e.wantStopAgain()
}
