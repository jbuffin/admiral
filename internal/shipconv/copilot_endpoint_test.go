package shipconv

// A Copilot permission answered at the ship's answer endpoint, through this package's real hooks to the scripted --ui-server.
// The endpoint tests sit here, not in ships, because ships cannot import shipconv.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

const permissionReason = "notification:permission_prompt"

// endpointShip is a Copilot ship whose conversation is open against the scripted server and whose pane is real.
type endpointShip struct {
	*permissionShip
	srv   *fakeUIServer
	mux   *http.ServeMux
	svc   *ships.Service
	path  string
	tmux  string
	sock  string
	stdin string
	pane  string
	item  string
	tt    *testing.T
}

func openEndpointShip(t *testing.T) *endpointShip {
	t.Helper()
	f := newFixture(t)
	path := f.seedCopilot()
	appendTo(t, path, toolStartLine("ev-1", "tc-1"))
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	ship := openOn(t, f, srv, path, nil)
	ship.peer.permissionEvent("permission.requested", "req-1", "tc-1")
	item := ship.sub.answerableID()

	e := endpointPane(t, f)
	e.permissionShip, e.srv, e.path, e.item = ship, srv, path, item
	return e
}

// endpointPane is the ships service main wires to f, over a real pane stopped on a permission prompt.
func endpointPane(t *testing.T, f *fixture) *endpointShip {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "ce")
	sock := filepath.Join(dir, "tmux.sock")
	h, _ := sessionhost.StartAt(tmux, sock)
	ctx := tmuxtest.Go(t, h.Run)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("within 10s: the tmux host never became ready")
	}
	stdin := filepath.Join(dir, "stdin")
	ready := filepath.Join(dir, "ready")
	for _, args := range [][]string{
		{"new-session", "-d", "-s", "pilot", "sh", "-c", "stty raw -echo; : > " + ready + "; exec cat > " + stdin, "sh", "--ui-server"},
		{"set-option", "-t", "pilot", "@admiral-name", "pilot"},
		{"set-option", "-t", "pilot", "@admiral-harness", "copilot"},
	} {
		if out, err := exec.Command(tmux, append([]string{"-S", sock}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	// Keys sent before the pane has raw mode on would be echoed and line-buffered, not read.
	eventually(t, "the pane to be reading", func() bool { _, err := os.Stat(ready); return err == nil })
	paneOut, err := exec.Command(tmux, "-S", sock, "list-panes", "-t", "pilot", "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := &ships.Service{Host: h, State: st, Hub: server.NewHub(),
		RiskAccepted: func(string, string) (string, bool, error) { return "darwin", true, nil },
		Launcher:     &launcher.Launcher{Home: dir, Tmux: tmux, Socket: sock, Ops: sessionhost.OpenAt(tmux, sock), Config: func() *config.Config { return &config.Config{} }},
		// The hooks main wires: the conversation service's, not stubs.
		ServerHandle:         f.svc.OpenHandleOfItem,
		ServerAnswer:         f.svc.Answer,
		ServerPermissionOpen: f.svc.PermissionOpen,
		ServerPrompts:        f.svc.OpenPermissions,
		ServerOvertaken:      f.svc.Overtaken,
		ServerItemSettled:    f.svc.ItemSettled,
		ServerAnswerWait:     5 * time.Second}
	mux := http.NewServeMux()
	svc.Routes(mux)
	e := &endpointShip{mux: mux, svc: svc, tmux: tmux, sock: sock, stdin: stdin, pane: strings.TrimSpace(string(paneOut)), tt: t}
	for _, o := range [][2]string{{"state", "needs_you"}, {"reason", permissionReason}} {
		e.setOption(o[0], o[1])
	}
	if err := h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *endpointShip) setOption(name, value string) {
	e.t().Helper()
	if out, err := exec.Command(e.tmux, "-S", e.sock, "set-option", "-p", "-t", e.pane, "@admiral-"+name, value).CombinedOutput(); err != nil {
		e.t().Fatalf("tmux set-option %s: %v: %s", name, err, out)
	}
}

func (e *endpointShip) t() *testing.T { return e.tt }

func (e *endpointShip) option(name string) string {
	out, _ := exec.Command(e.tmux, "-S", e.sock, "show-options", "-p", "-v", "-t", e.pane, "@admiral-"+name).Output()
	return strings.TrimSpace(string(out))
}

type endpointReply struct {
	code int
	body map[string]any
}

// post sends the engineer's answer to the ship's item; the reply arrives when the endpoint is done.
func (e *endpointShip) post(choice string) <-chan endpointReply {
	return e.postFor(choice, e.item, "")
}

// postFor answers the named item, under a stop id when one is given.
func (e *endpointShip) postFor(choice, item, stopID string) <-chan endpointReply {
	req := map[string]any{"card": "permission", "reason": permissionReason, "choice": choice, "item": item}
	if stopID != "" {
		req["stop_id"] = stopID
	}
	body, _ := json.Marshal(req)
	out := make(chan endpointReply, 1)
	go func() {
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/pilot/answer", strings.NewReader(string(body))))
		var got map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		out <- endpointReply{rec.Code, got}
	}()
	return out
}

func (e *endpointShip) reply(ch <-chan endpointReply) endpointReply {
	e.t().Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		e.t().Fatal("within 10s: the answer endpoint never replied")
		return endpointReply{}
	}
}

// keysRead is what the pane has read once a marker typed after the answer has come through.
func (e *endpointShip) keysRead() string {
	e.t().Helper()
	const marker = "~"
	if err := exec.Command(e.tmux, "-S", e.sock, "send-keys", "-t", e.pane, "-l", marker).Run(); err != nil {
		e.t().Fatal(err)
	}
	var got string
	eventually(e.t(), "the marker to reach the pane", func() bool {
		b, _ := os.ReadFile(e.stdin)
		got = string(b)
		return strings.HasSuffix(got, marker)
	})
	return strings.TrimSuffix(got, marker)
}

func (e *endpointShip) serverSaw() map[string]any {
	e.t().Helper()
	return e.peer.nextCall(permissionCall)
}

func replyTo(call map[string]any, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": call["id"], "result": result}
}

func wantEndpoint(t *testing.T, got endpointReply, want map[string]any) {
	t.Helper()
	if got.code != http.StatusOK || len(got.body) != len(want) {
		t.Fatalf("reply = %d %v, want 200 %v", got.code, got.body, want)
	}
	for k, v := range want {
		if got.body[k] != v {
			t.Errorf("reply = %v, want %v", got.body, want)
		}
	}
}

func TestAnAllowAtTheEndpointReachesTheServerAsApproveOnceAndTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("allow")
	call := e.serverSaw()
	params, _ := call["params"].(map[string]any)
	result, _ := params["result"].(map[string]any)
	if params["requestId"] != "req-1" || result["kind"] != "approve-once" {
		t.Errorf("the server was sent %v, want approve-once for req-1", params)
	}
	e.peer.send(replyTo(call, map[string]any{"success": true}))
	wantEndpoint(t, e.reply(res), map[string]any{"answered": true, "sent": "server"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
	if got := e.option("state"); got == "needs_you" {
		t.Errorf("the pane's state after the allow = %q, want it cleared", got)
	}
}

func TestADenyAtTheEndpointThatLostTheRaceIsAnsweredInTheTerminalAndTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("deny")
	e.peer.send(replyTo(e.serverSaw(), map[string]any{"success": false}))
	wantEndpoint(t, e.reply(res), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerAtTheEndpointThatTheServerHasNoMethodForFallsBackToKeys(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("allow")
	call := e.serverSaw()
	e.peer.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "error": map[string]any{"code": -32601, "message": "Unhandled method session.permissions.handlePendingPermissionRequest"}})
	got := e.reply(res)
	if got.code != http.StatusOK || got.body["sent"] != "keys" || got.body["answered"] != true || !strings.Contains(got.body["fallback"].(string), "Unhandled method") {
		t.Fatalf("reply = %d %v, want 200 answered, sent keys, with the server's words as the fallback", got.code, got.body)
	}
	if keys := e.keysRead(); keys != "1" {
		t.Errorf("the pane read %q, want 1", keys)
	}
}

func TestAnAnswerAtTheEndpointTheServerNeverConfirmsSendsNoKeys(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("allow")
	// A reply with no success field: the server may or may not have taken it.
	e.peer.send(replyTo(e.serverSaw(), map[string]any{}))
	wantEndpoint(t, e.reply(res), map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerAtTheEndpointWhoseConnectionDropsAfterTheSendIsUnconfirmed(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("allow")
	e.serverSaw()
	e.peer.c.Close()
	wantEndpoint(t, e.reply(res), map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

// afterLookup runs fn between the endpoint finding the prompt's handle and sending the answer.
func (e *endpointShip) afterLookup(inner func(session, itemID string) (conversation.AnswerHandle, bool), fn func()) {
	e.svc.ServerHandle = func(session, itemID string) (conversation.AnswerHandle, bool) {
		h, ok := inner(session, itemID)
		if ok {
			fn()
		}
		return h, ok
	}
}

func TestAnAnswerAtTheEndpointThatTheServerLeavesUnansweredPastTheWaitIsUnconfirmed(t *testing.T) {
	e := openEndpointShip(t)
	e.svc.ServerAnswerWait = 50 * time.Millisecond
	res := e.post("allow")
	e.serverSaw() // sent, and never replied to
	wantEndpoint(t, e.reply(res), map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerAtTheEndpointForAPromptThatEndedBetweenLookupAndSendIsAnsweredInTheTerminal(t *testing.T) {
	e := openEndpointShip(t)
	e.afterLookup(e.svc.ServerHandle, func() {
		e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
		e.peer.barrier(e.sub, "ended")
	})
	wantEndpoint(t, e.reply(e.post("allow")), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnErrorReplyAtTheEndpointAfterTheCompletionWasSeenIsAnsweredInTheTerminal(t *testing.T) {
	e := openEndpointShip(t)
	res := e.post("allow")
	call := e.serverSaw()
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.barrier(e.sub, "ended")
	e.peer.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "error": map[string]any{"code": -32000, "message": "no such pending request"}})
	wantEndpoint(t, e.reply(res), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerAtTheEndpointWhoseConnectionWentBeforeTheSendFallsBackToKeys(t *testing.T) {
	e := openEndpointShip(t)
	e.afterLookup(e.svc.ServerHandle, func() {
		e.peer.c.Close()
		eventually(e.t(), "the reader to see the connection go", func() bool { return !e.f.svc.PermissionOpen("pilot", "") })
	})
	got := e.reply(e.post("allow"))
	if got.code != http.StatusOK || got.body["sent"] != "keys" || got.body["fallback"] == nil {
		t.Fatalf("reply = %d %v, want 200 sent keys with a fallback reason", got.code, got.body)
	}
	if keys := e.keysRead(); keys != "1" {
		t.Errorf("the pane read %q, want 1", keys)
	}
}

// openSecondPrompt opens a second permission prompt on the ship and gives its item id.
func (e *endpointShip) openSecondPrompt() string {
	e.tt.Helper()
	appendTo(e.tt, e.path, toolStartLine("ev-2", "tc-2"))
	e.peer.permissionEvent("permission.requested", "req-2", "tc-2")
	return e.sub.answerableID()
}

func TestARepeatedAnswerForAPromptThatWasAnsweredTypesNothingAndTheNextPromptStillAnswers(t *testing.T) {
	const stop = "0123456789abcdef"
	e := openEndpointShip(t)
	e.setOption(sessionhost.OptStopID, stop)
	second := e.openSecondPrompt()

	first := e.postFor("allow", e.item, stop)
	e.peer.send(replyTo(e.serverSaw(), map[string]any{"success": true}))
	wantEndpoint(t, e.reply(first), map[string]any{"answered": true, "sent": "server"})
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.barrier(e.sub, "A closed")

	for _, stopID := range []string{stop, ""} {
		wantEndpoint(t, e.reply(e.postFor("allow", e.item, stopID)), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	}
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q after the repeats, want no keys", keys)
	}
	if st := e.option("state"); st != "needs_you" {
		t.Errorf("the pane's state after the repeats = %q, want B still needing the engineer", st)
	}

	next := e.postFor("allow", second, stop)
	call := e.serverSaw()
	if params, _ := call["params"].(map[string]any); params["requestId"] != "req-2" {
		t.Errorf("the server was sent %v, want B's request", params)
	}
	e.peer.send(replyTo(call, map[string]any{"success": true}))
	wantEndpoint(t, e.reply(next), map[string]any{"answered": true, "sent": "server"})
}

func TestARepeatedAnswerBeforeTheCompletionIsSeenTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	e.openSecondPrompt()
	first := e.post("deny")
	e.peer.send(replyTo(e.serverSaw(), map[string]any{"success": true}))
	e.reply(first)
	// A's completion has not been read yet: the prompt is still open, and the server must not be asked again.
	wantEndpoint(t, e.reply(e.post("deny")), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestARepeatOfAnUnconfirmedAnswerIsUnconfirmedAgainAndTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	e.openSecondPrompt()
	first := e.post("allow")
	e.peer.send(replyTo(e.serverSaw(), map[string]any{}))
	wantEndpoint(t, e.reply(first), map[string]any{"answered": false, "outcome": "unconfirmed"})
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.barrier(e.sub, "A closed")
	wantEndpoint(t, e.reply(e.post("allow")), map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerForAPromptTheTerminalEndedTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	e.openSecondPrompt()
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.barrier(e.sub, "A closed")
	wantEndpoint(t, e.reply(e.post("allow")), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestARepeatAfterTheConnectionDroppedBeforeTheCompletionTypesNothing(t *testing.T) {
	for name, want := range map[string]string{"unconfirmed": "unconfirmed", "answered": "answered_in_terminal"} {
		t.Run(name, func(t *testing.T) {
			e := openEndpointShip(t)
			first := e.post("allow")
			call := e.serverSaw()
			if name == "answered" {
				e.peer.send(replyTo(call, map[string]any{"success": true}))
				e.reply(first)
				e.peer.c.Close()
			} else {
				e.peer.c.Close()
				e.reply(first)
			}
			eventually(e.t(), "the reader to see the connection go", func() bool { return !e.f.svc.PermissionOpen("pilot", "") })
			wantEndpoint(t, e.reply(e.post("allow")), map[string]any{"answered": false, "outcome": want})
			if keys := e.keysRead(); keys != "" {
				t.Errorf("the pane read %q, want no keys", keys)
			}
		})
	}
}

func TestARepeatOfAnUnconfirmedAnswerWithItsStopIdIsUnconfirmedToo(t *testing.T) {
	const stop = "0123456789abcdef"
	e := openEndpointShip(t)
	e.setOption(sessionhost.OptStopID, stop)
	e.openSecondPrompt()
	first := e.postFor("allow", e.item, stop)
	e.peer.send(replyTo(e.serverSaw(), map[string]any{}))
	wantEndpoint(t, e.reply(first), map[string]any{"answered": false, "outcome": "unconfirmed"})
	wantEndpoint(t, e.reply(e.postFor("allow", e.item, stop)), map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestAnAnswerForTheSameCallUnderANewRequestIsSentToTheServer(t *testing.T) {
	e := openEndpointShip(t)
	first := e.post("allow")
	e.peer.send(replyTo(e.serverSaw(), map[string]any{"success": true}))
	e.reply(first)
	e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
	e.peer.permissionEvent("permission.requested", "req-3", "tc-1")
	e.peer.barrier(e.sub, "asked again")
	again := e.post("allow")
	call := e.serverSaw()
	if params, _ := call["params"].(map[string]any); params["requestId"] != "req-3" {
		t.Errorf("the server was sent %v, want the new request", params)
	}
	e.peer.send(replyTo(call, map[string]any{"success": true}))
	wantEndpoint(t, e.reply(again), map[string]any{"answered": true, "sent": "server"})
}

func TestAnAnswerForAPromptThatEndsBetweenTheCheckAndTheLookupTypesNothing(t *testing.T) {
	e := openEndpointShip(t)
	inner := e.svc.ServerHandle
	first := true
	e.svc.ServerHandle = func(session, itemID string) (conversation.AnswerHandle, bool) {
		h, ok := inner(session, itemID)
		if first && ok {
			first = false
			e.peer.permissionEvent("permission.completed", "req-1", "tc-1")
			e.peer.barrier(e.sub, "ended")
			return h, false // the lookup that follows the check finds the prompt gone
		}
		return inner(session, itemID)
	}
	wantEndpoint(t, e.reply(e.post("allow")), map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the pane read %q, want no keys", keys)
	}
}

func TestACardTapRepeatingARuleAnsweredItemTypesNothing(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	e := endpointPane(t, r.f)
	r.f.svc.RuleSettled = e.svc.RuleSettled
	r.start(t)
	peer := r.dialed(t)
	sub := dial(t, serve(t, r.f))
	sub.send("conversation_open", "pilot")
	sub.opened("pilot")

	peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid,
		"event": json.RawMessage(toolStartLine("ev-1", callOf("req-1")))}})
	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", true)
	received(t, r.ruled, "the rule's answer")
	peer.permissionEvent("permission.completed", "req-1", callOf("req-1"))
	done := fmt.Sprintf(`{"type":"tool.execution_complete","id":"ev-1-done","parentId":null,"timestamp":"2026-01-02T03:04:09.000Z","data":{"toolCallId":%q,"success":true,"result":{"content":"ok"}}}`, callOf("req-1"))
	appendTo(t, r.path, done+"\n")
	for seen := false; !seen; {
		items, _ := sub.next("the call pushed as done")["items"].([]any)
		for _, it := range items {
			o := it.(map[string]any)
			tool, _ := o["tool"].(map[string]any)
			seen = seen || o["id"] == "ev-1" && tool != nil && tool["done"] == true
		}
	}
	// The pane stops on a prompt no rule covers, so keys would answer it.
	peer.asks("req-2", nil, "rm")

	got := <-e.postFor("allow", "ev-1", "")
	if got.body["answered"] != false || got.body["outcome"] != "answered_in_terminal" {
		t.Errorf("the tap replied %d %v, want it already answered", got.code, got.body)
	}
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the tap typed %q into the pane", keys)
	}
}

func TestACardTapInALaterRoundRepeatingAnUnwatchedRuleAnswerTypesNothing(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	e := endpointPane(t, r.f)
	r.f.svc.RuleSettled = e.svc.RuleSettled
	r.f.svc.liveRound = func(ships.Ship) int { return 1 }
	r.start(t)
	peer := r.dialed(t)

	peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid,
		"event": json.RawMessage(toolStartLine("ev-1", callOf("req-1")))}})
	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", true)
	received(t, r.ruled, "the rule's answer")
	peer.asks("req-2", nil, "rm")

	got := <-e.postFor("allow", "r1:ev-1", "")
	if got.body["answered"] != false || got.body["outcome"] != "answered_in_terminal" {
		t.Errorf("the tap replied %d %v, want it already answered", got.code, got.body)
	}
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the tap typed %q into the pane", keys)
	}
}

func TestACardTapAfterARuleAnswerThatMayHaveLandedTypesNothing(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	e := endpointPane(t, r.f)
	settled := make(chan struct{}, 1)
	r.f.svc.RuleSettled = func(session, item, request string, outcome conversation.AnswerOutcome) {
		e.svc.RuleSettled(session, item, request, outcome)
		settled <- struct{}{}
	}
	r.start(t)
	peer := r.dialed(t)

	peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid,
		"event": json.RawMessage(toolStartLine("ev-1", callOf("req-1")))}})
	peer.asks("req-1", nil, "go test")
	peer.nextCall(permissionCall)
	peer.c.Close() // no reply, and no server route left for the tap
	received(t, settled, "the rule's answer")

	got := <-e.postFor("allow", "ev-1", "")
	if got.body["answered"] != false || got.body["outcome"] != "unconfirmed" {
		t.Errorf("the tap replied %d %v, want unconfirmed", got.code, got.body)
	}
	if keys := e.keysRead(); keys != "" {
		t.Errorf("the tap typed %q into the pane", keys)
	}
}
