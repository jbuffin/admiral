package ships

// A Copilot permission card answered over the ship's ui-server: what it sends, what it logs and when it falls back to keys.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

const permReason = "notification:permission_prompt"

type serverCall struct {
	session, requestID string
	answer             conversation.Answer
	stopMark           string // @admiral-stop-answered while the call was in flight
}

// serverRig is an answer pane whose ui-server hooks are stubs.
type serverRig struct {
	*answerPane
	mu      sync.Mutex
	handles map[string]conversation.AnswerHandle
	asked   []string
	calls   []serverCall
	outcome conversation.AnswerOutcome
	// otherOpen is the requests, besides the one asked about, that the server has open prompts for.
	otherOpen []string
	// settled is the items whose prompt ended or was answered, as the conversation reader says.
	settled map[string]bool
	// during runs inside the server call, in place of the stub's usual reply.
	during func(ctx context.Context) conversation.AnswerOutcome
}

func newServerRig(t *testing.T) *serverRig {
	t.Helper()
	r := &serverRig{answerPane: newAnswerPane(t, "copilot", nil), outcome: conversation.AnswerOutcome{Status: conversation.Answered},
		handles: map[string]conversation.AnswerHandle{"r1:ev-1": {Kind: conversation.HandlePermission, RequestID: "req-1", ToolCallID: "tc-1"}}}
	r.s.ServerHandle = func(session, item string) (conversation.AnswerHandle, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.asked = append(r.asked, item)
		h, ok := r.handles[item]
		return h, ok
	}
	r.s.ServerAnswer = func(ctx context.Context, session, requestID string, a conversation.Answer) conversation.AnswerOutcome {
		mark := r.option(sessionhost.OptStopAnswered)
		r.mu.Lock()
		r.calls = append(r.calls, serverCall{session, requestID, a, mark})
		during, out := r.during, r.outcome
		r.mu.Unlock()
		if during != nil {
			return during(ctx)
		}
		return out
	}
	r.s.ServerItemSettled = func(session, item string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.settled[item]
	}
	r.s.ServerPermissionOpen = func(session, except string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, id := range r.otherOpen {
			if id != except {
				return true
			}
		}
		return false
	}
	r.s.ServerPrompts = func(string) []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return append([]string(nil), r.otherOpen...)
	}
	return r
}

func (r *serverRig) sentCalls() []serverCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]serverCall(nil), r.calls...)
}

func (r *serverRig) askedItems() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.asked...)
}

// permission posts a permission answer for the conversation item and decodes the reply into a fresh value.
func (r *serverRig) permission(choice, item, feedback, stopID string) (int, map[string]any) {
	r.t.Helper()
	body := map[string]any{"card": "permission", "reason": permReason, "choice": choice}
	for k, v := range map[string]string{"item": item, "feedback": feedback, "stop_id": stopID} {
		if v != "" {
			body[k] = v
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	code, raw := r.post(string(b))
	var got map[string]any
	_ = json.Unmarshal([]byte(raw), &got)
	return code, got
}

// keysAfter is every key the pane has read once a marker typed after the answer has come through: a signal, not a wait.
func (r *serverRig) keysAfter() string {
	r.t.Helper()
	const marker = "~"
	if err := r.s.Host.SendText(context.Background(), sessionhost.PaneID(r.hostPane()), marker); err != nil {
		r.t.Fatal(err)
	}
	waitUntil(r.t, "the marker to reach the pane", func() bool { return strings.HasSuffix(r.read(), marker) })
	return strings.TrimSuffix(r.read(), marker)
}

func (r *serverRig) logFile() string {
	home, err := filepath.Abs(r.s.Launcher.Home)
	if err != nil {
		r.t.Fatal(err)
	}
	p, _ := permlog.Path(home, "alpha")
	b, _ := os.ReadFile(p)
	return string(b)
}

func (r *serverRig) records() []permlog.Record {
	r.t.Helper()
	home, _ := filepath.Abs(r.s.Launcher.Home)
	recs, err := permlog.Read(home, "alpha")
	if err != nil {
		r.t.Fatal(err)
	}
	return recs
}

// prompted logs the harness's own ask for the request, so the card's event has a record to fold into.
func (r *serverRig) prompted(id string) {
	r.t.Helper()
	home, _ := filepath.Abs(r.s.Launcher.Home)
	if err := permlog.Append(home, "alpha", permlog.Event{Ev: "launch", Harness: "copilot"},
		permlog.Event{Ev: "ask", ID: id, Call: &permlog.Call{Tool: "bash", Kind: "shell", Command: "ls"}}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *serverRig) answeredByHarness(id string, ans permlog.Answer, by permlog.By) {
	r.t.Helper()
	home, _ := filepath.Abs(r.s.Launcher.Home)
	if err := permlog.Append(home, "alpha", permlog.Event{Ev: "answer", ID: id, Answer: ans, By: by}); err != nil {
		r.t.Fatal(err)
	}
}

func wantReply(t *testing.T, code int, got map[string]any, want map[string]any) {
	t.Helper()
	if code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("the reply = %d %v, want 200 %v", code, got, want)
	}
}

func TestAnAllowOverTheServerSendsApproveOnceAndNoKeys(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	id := r.stopID()
	r.prompted("req-1")
	code, got := r.permission("allow", "r1:ev-1", "", id)
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "server"})
	calls := r.sentCalls()
	if len(calls) != 1 || calls[0].requestID != "req-1" || !reflect.DeepEqual(calls[0].answer, conversation.ApproveOnce()) {
		t.Fatalf("the server was sent %+v, want one approve-once for req-1", calls)
	}
	if calls[0].stopMark != id {
		t.Errorf("the stop's answered mark while the answer was in flight = %q, want %q", calls[0].stopMark, id)
	}
	if asked := r.askedItems(); !reflect.DeepEqual(asked, []string{"r1:ev-1"}) {
		t.Errorf("the hook was asked for items %q, want the id as the client sent it", asked)
	}
	if keys := r.keysAfter(); keys != "" {
		t.Errorf("the pane read %q before the marker, want no keys", keys)
	}
	if st := r.option("state"); st == "needs_you" {
		t.Errorf("the pane is still needs_you after an allow")
	}
	r.answeredByHarness("req-1", permlog.Allow, permlog.Unknown)
	recs := r.records()
	if len(recs) != 1 || recs[0].Via != permlog.Card || recs[0].Sent != "server" {
		t.Errorf("the log folds to %+v, want one record answered via the card, sent server", recs)
	}
	if !strings.Contains(r.logFile(), `"id":"req-1"`) || !strings.Contains(r.logFile(), `"ev":"card"`) {
		t.Errorf("the log = %s, want a card event with the request id", r.logFile())
	}
}

func TestADenyWithFeedbackOverTheServerSendsRejectAndLogsNoText(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	code, got := r.permission("deny", "r1:ev-1", "use rg instead of grep", "")
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "server"})
	calls := r.sentCalls()
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].answer, conversation.Reject("use rg instead of grep")) {
		t.Fatalf("the server was sent %+v, want one reject with the feedback", calls)
	}
	if keys := r.keysAfter(); keys != "" {
		t.Errorf("the pane read %q before the marker, want no keys", keys)
	}
	if got := r.reason(); got != "stop" {
		t.Errorf("the pane's reason after a deny = %q, want stop", got)
	}
	if log := r.logFile(); strings.Contains(log, "rg") || !strings.Contains(log, `"sent":"server"`) {
		t.Errorf("the log = %s, want the sent field and no feedback text", log)
	}
}

func TestADenyWithoutFeedbackOverTheServerSendsAPlainReject(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	code, got := r.permission("deny", "r1:ev-1", "", "")
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "server"})
	if calls := r.sentCalls(); len(calls) != 1 || !reflect.DeepEqual(calls[0].answer, conversation.Reject("")) {
		t.Errorf("the server was sent %+v, want one reject", calls)
	}
}

func TestAnAnswerOverTheServerNeedsNoNeedsYouStopOnThePane(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	code, got := r.permission("allow", "r1:ev-1", "", "")
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "server"})
	if len(r.sentCalls()) != 1 {
		t.Errorf("the server saw %d answers, want 1: the open handle is the proof the prompt is open", len(r.sentCalls()))
	}
}

func TestAnAnswerThatLostTheRaceIsAnsweredInTheTerminalAndSendsAndLogsNothing(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.outcome = conversation.AnswerOutcome{Status: conversation.LostRace}
	r.needsYou(permReason)
	id := r.stopID()
	code, got := r.permission("allow", "r1:ev-1", "", id)
	wantReply(t, code, got, map[string]any{"answered": false, "outcome": "answered_in_terminal"})
	if len(r.sentCalls()) != 1 {
		t.Fatalf("the server saw %d answers, want 1", len(r.sentCalls()))
	}
	if keys := r.keysAfter(); keys != "" {
		t.Errorf("the pane read %q before the marker, want no keys", keys)
	}
	if log := r.logFile(); strings.Contains(log, `"ev":"card"`) {
		t.Errorf("the log = %s, want no card event for an answer the terminal won", log)
	}
	if got := r.option(sessionhost.OptStopAnswered); got != id {
		t.Errorf("the stop's answered mark = %q, want %q: the prompt was answered", got, id)
	}
}

func TestAnAnswerTheServerMayHaveTakenSendsNoKeysAndLogsNothing(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.outcome = conversation.AnswerOutcome{Status: conversation.CannotAnswer, Unsure: true, Reason: "no reply"}
	r.needsYou(permReason)
	id := r.stopID()
	code, got := r.permission("allow", "r1:ev-1", "", id)
	wantReply(t, code, got, map[string]any{"answered": false, "outcome": "unconfirmed"})
	if keys := r.keysAfter(); keys != "" {
		t.Errorf("the pane read %q before the marker, want no keys: they could answer the next prompt", keys)
	}
	if strings.Contains(r.logFile(), `"ev":"card"`) {
		t.Errorf("the log = %s, want no card event for an answer nobody confirmed", r.logFile())
	}
	if got := r.option(sessionhost.OptStopAnswered); got != id {
		t.Errorf("the stop's answered mark = %q, want %q: the answer may have been taken", got, id)
	}
}

func TestAServerThatAnswersAfterTheWaitIsUnconfirmedAndTheWaitIsTheServicesOwn(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.s.ServerAnswerWait = time.Millisecond
	r.during = func(ctx context.Context) conversation.AnswerOutcome {
		<-ctx.Done()
		return conversation.AnswerOutcome{Status: conversation.CannotAnswer, Unsure: true, Reason: ctx.Err().Error()}
	}
	r.needsYou(permReason)
	code, got := r.permission("allow", "r1:ev-1", "", "")
	wantReply(t, code, got, map[string]any{"answered": false, "outcome": "unconfirmed"})
}

func TestTheServerWaitDefaultsToTenSeconds(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	var left time.Duration
	r.during = func(ctx context.Context) conversation.AnswerOutcome {
		dl, _ := ctx.Deadline()
		left = time.Until(dl)
		return conversation.AnswerOutcome{Status: conversation.Answered}
	}
	r.needsYou(permReason)
	r.permission("allow", "r1:ev-1", "", "")
	if left <= 5*time.Second || left > DefaultServerAnswerWait {
		t.Errorf("the server's reply was bounded by %v, want about %v", left, DefaultServerAnswerWait)
	}
}

func TestAKeysFallbackIsRefusedWhenThePaneMovedOnToAnotherStop(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.during = func(context.Context) conversation.AnswerOutcome {
		// The terminal answered and Copilot asked about something else while the server call was out.
		if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-p", "-t", r.pane, "@admiral-"+sessionhost.OptStopID, "0123456789abcdef").CombinedOutput(); err != nil {
			t.Errorf("tmux set-option: %v: %s", err, out)
		}
		return conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "Request not found"}
	}
	r.needsYou(permReason)
	id := r.stopID()
	code, got := r.permission("allow", "r1:ev-1", "", id)
	if code != http.StatusConflict {
		t.Fatalf("the fallback for a stop that moved on = %d %v, want 409", code, got)
	}
	if keys := r.keysAfter(); keys != "" {
		t.Errorf("the pane read %q before the marker, want no keys", keys)
	}
}

func TestAKeysFallbackKeepsGoingWhenTheStopIsTheSame(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.outcome = conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "method not found"}
	r.needsYou(permReason)
	id := r.stopID()
	code, got := r.permission("allow", "r1:ev-1", "", id)
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "keys", "fallback": "method not found"})
	if keys := r.sent("1"); keys != "1" {
		t.Errorf("the pane read %q, want 1", keys)
	}
}

func TestAServerAllowKeepsTheStopWhileAnotherPromptIsOpenAndAKeysAnswerDoesNot(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.otherOpen = []string{"req-2"}
	r.needsYou(permReason)
	code, got := r.permission("allow", "r1:ev-1", "", "")
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "server"})
	if st, why := r.option("state"), r.reason(); st != "needs_you" || why != permReason {
		t.Errorf("the pane after a server allow with another prompt open = %s %s, want it still needing the engineer", st, why)
	}
	if !strings.Contains(r.logFile(), `"ev":"card"`) {
		t.Errorf("the log = %s, want the card event all the same", r.logFile())
	}
	// The answered prompt itself, still open when the reply came, is not another prompt.
	r = newServerRig(t)
	r.otherOpen = []string{"req-1"}
	r.needsYou(permReason)
	r.permission("allow", "r1:ev-1", "", "")
	if st := r.option("state"); st != "working" {
		t.Errorf("the pane after a server allow with only its own prompt open = %q, want working", st)
	}
}

func TestAServerAnswerWithAnotherPromptOpenLeavesTheOtherAnswerableByItsItem(t *testing.T) {
	t.Parallel()
	for _, choice := range []string{"allow", "deny"} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()
			r := newServerRig(t)
			r.otherOpen = []string{"req-2"}
			r.handles["r1:ev-2"] = conversation.AnswerHandle{Kind: conversation.HandlePermission, RequestID: "req-2", ToolCallID: "tc-2"}
			r.needsYou(permReason)
			id := r.stopID()
			body := func(item string) string {
				return `{"card":"permission","reason":"permission:Edit","choice":"` + choice + `","item":"` + item + `","stop_id":"` + id + `"}`
			}
			if code, msg := r.post(body("r1:ev-1")); code != http.StatusOK {
				t.Fatalf("the first answer = %d %s, want 200", code, msg)
			}
			if next := r.stopID(); next == id {
				t.Errorf("the stop id is still %q, want one of the other prompt's own", id)
			}
			if st, why := r.option("state"), r.reason(); st != "needs_you" || why != permReason {
				t.Errorf("the pane = %s %s, want it untouched for the other prompt", st, why)
			}
			// The first prompt's completion has been read; the other prompt is answered by its item, though its stop id is old.
			r.mu.Lock()
			r.settled = map[string]bool{"r1:ev-1": true}
			r.mu.Unlock()
			if code, msg := r.post(body("r1:ev-2")); code != http.StatusOK {
				t.Errorf("the second prompt's answer by item under the old stop = %d %s, want 200", code, msg)
			}
		})
	}
}

func TestARepeatedAnswerForASettledPromptTypesNothingWithOrWithoutAStopId(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.settled = map[string]bool{"r1:ev-1": true}
	r.needsYou(permReason)
	id := r.stopID()
	for _, body := range []string{
		`{"card":"permission","reason":"permission:Edit","choice":"allow","item":"r1:ev-1","stop_id":"` + id + `"}`,
		`{"card":"permission","reason":"permission:Edit","choice":"allow","item":"r1:ev-1"}`,
	} {
		code, msg := r.post(body)
		if code != http.StatusOK || !strings.Contains(msg, `"outcome":"answered_in_terminal"`) {
			t.Errorf("a repeat = %d %s, want 200 answered_in_terminal", code, msg)
		}
	}
	if len(r.sentCalls()) != 0 {
		t.Errorf("the server saw %d answers, want none", len(r.sentCalls()))
	}
	if st := r.option("state"); st != "needs_you" {
		t.Errorf("the pane's state = %q, want it still needing the engineer", st)
	}
}

func TestAnAnswerTheServerCannotTakeFallsBackToKeysAndSendsNoFeedback(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.outcome = conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "method not found"}
	r.needsYou(permReason)
	code, got := r.permission("deny", "r1:ev-1", "not that", "")
	wantReply(t, code, got, map[string]any{"answered": true, "sent": "keys", "fallback": "method not found"})
	if calls := r.sentCalls(); len(calls) != 1 {
		t.Errorf("the server saw %d answers, want 1 try", len(calls))
	}
	if keys := r.sent("\x1b"); keys != "\x1b" {
		t.Errorf("the pane read %q, want only Esc: the feedback is not typed", keys)
	}
	if log := r.logFile(); strings.Contains(log, "not that") || !strings.Contains(log, `"sent":"keys"`) {
		t.Errorf("the log = %s, want sent keys and no feedback", log)
	}
}

func TestAKeysRefusalAfterAFallbackIsA409AndLeavesTheStopOpen(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.outcome = conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "method not found"}
	r.needsYou(permReason)
	id := r.stopID()
	body := `{"card":"permission","reason":"permission:Edit","choice":"allow","item":"r1:ev-1","stop_id":"` + id + `"}`
	if code, msg := r.post(body); code != http.StatusConflict {
		t.Fatalf("a fallback the keys gate refuses = %d %s, want 409", code, msg)
	}
	if len(r.sentCalls()) != 1 {
		t.Fatalf("the server saw %d answers, want 1 try before the fallback", len(r.sentCalls()))
	}
	if got := r.option(sessionhost.OptStopAnswered); got != "" {
		t.Errorf("the stop's answered mark = %q, want it undone: nothing answered the stop", got)
	}
}

func TestAnAnswerThatCannotUseTheServerKeepsTheKeysPath(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		setup func(r *serverRig)
		item  string
	}{
		"no item":   {func(r *serverRig) {}, ""},
		"no handle": {func(r *serverRig) {}, "r1:other"},
		"no hook":   {func(r *serverRig) { r.s.ServerHandle, r.s.ServerAnswer = nil, nil }, "r1:ev-1"},
		"another kind": {func(r *serverRig) {
			r.handles["r1:ev-1"] = conversation.AnswerHandle{Kind: conversation.HandleUserInput, RequestID: "req-1"}
		}, "r1:ev-1"},
		"a closed line": {func(r *serverRig) { delete(r.handles, "r1:ev-1") }, "r1:ev-1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newServerRig(t)
			c.setup(r)
			r.needsYou(permReason)
			code, got := r.permission("deny", c.item, "ignored feedback", "")
			wantReply(t, code, got, map[string]any{"answered": true, "sent": "keys"})
			if len(r.sentCalls()) != 0 {
				t.Errorf("the server saw %d answers, want none", len(r.sentCalls()))
			}
			if keys := r.sent("\x1b"); keys != "\x1b" {
				t.Errorf("the pane read %q, want only Esc: feedback given on the keys path is dropped", keys)
			}
		})
	}
}

func TestAnAdmiralBotAnswerKeepsTheKeysPathEvenWithAnOpenHandle(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	id := r.stopID()
	body := `{"card":"permission","reason":"` + permReason + `","choice":"allow","item":"r1:ev-1","stop_id":"` + id + `"}`
	code, msg := r.postAs("work", "/answer", body)
	if code != http.StatusOK || !strings.Contains(msg, `"sent":"keys"`) {
		t.Errorf("AdmiralBot's answer = %d %s, want 200 sent keys", code, msg)
	}
	if len(r.sentCalls()) != 0 {
		t.Errorf("the server saw %d answers from AdmiralBot, want none", len(r.sentCalls()))
	}
	if keys := r.sent("1"); keys != "1" {
		t.Errorf("the pane read %q, want 1", keys)
	}
}

func TestFeedbackIsOnlyForADenyAndStopsAt2000Runes(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	if code, _ := r.permission("deny", "r1:ev-1", strings.Repeat("é", 2001), ""); code != http.StatusBadRequest {
		t.Errorf("2001 runes of feedback = %d, want 400", code)
	}
	if code, _ := r.permission("allow", "r1:ev-1", "why", ""); code != http.StatusBadRequest {
		t.Errorf("feedback with an allow = %d, want 400", code)
	}
	code, msg := r.post(`{"card":"question","reason":"question","item":"q","option":1,"feedback":"why"}`)
	if code != http.StatusBadRequest {
		t.Errorf("feedback on a question card = %d %s, want 400", code, msg)
	}
	if n := len(r.sentCalls()); n != 0 {
		t.Fatalf("the server saw %d answers for refused requests, want none", n)
	}
	if code, got := r.permission("deny", "r1:ev-1", strings.Repeat("é", 2000), ""); code != http.StatusOK || got["sent"] != "server" {
		t.Errorf("2000 runes of feedback = %d %v, want 200 sent server", code, got)
	}
	if calls := r.sentCalls(); len(calls) != 1 || !reflect.DeepEqual(calls[0].answer, conversation.Reject(strings.Repeat("é", 2000))) {
		t.Errorf("the server was sent %+v, want the whole 2000 runes", calls)
	}
}

func TestAnExitedShipGetsNoServerCall(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.handles["r1:ev-2"] = conversation.AnswerHandle{Kind: conversation.HandlePermission, RequestID: "req-2", ToolCallID: "tc-2"}
	r.needsYou(permReason)
	if code, got := r.permission("allow", "r1:ev-1", "", ""); code != http.StatusOK || got["sent"] != "server" {
		t.Fatalf("the live ship's answer = %d %v, want 200 sent server", code, got)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-t", "alpha", "remain-on-exit", "on").CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v: %s", err, out)
	}
	tmuxtest.Respawn(t, r.tmux, r.sock, r.pane, "exit 1")
	waitUntil(t, "the pane to show as exited", func() bool {
		_ = r.s.Host.Sync(context.Background())
		sess, ok := r.s.find("alpha")
		return ok && sess.PaneDead && sess.ExitStatus == 1
	})
	code, got := r.permission("allow", "r1:ev-2", "", "")
	if code != http.StatusConflict {
		t.Errorf("an answer to an exited ship = %d %v, want 409", code, got)
	}
	if n := len(r.sentCalls()); n != 1 {
		t.Errorf("the server saw %d answers, want only the live ship's one", n)
	}
}

func TestAPromptAnsweredInTheTerminalClearsOnlyAPermissionPromptStop(t *testing.T) {
	t.Parallel()
	p := newServerRig(t)
	p.needsYou("question")
	p.s.TerminalAnswered("alpha", false)
	if st, why := p.option("state"), p.reason(); st != "needs_you" || why != "question" {
		t.Fatalf("a question's stop after a terminal answer to a permission prompt = %s %s, want it left alone", st, why)
	}
	p.needsYou(permReason)
	p.s.TerminalAnswered("alpha", false)
	if st := p.option("state"); st != "working" {
		t.Errorf("the pane's state after the clear = %q, want working", st)
	}
	if strings.Contains(p.logFile(), `"ev":"card"`) {
		t.Errorf("the clear wrote a card event: %s", p.logFile())
	}
}

func TestADenyTypedInTheTerminalLeavesTheShipNeedingTheEngineer(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	r.s.TerminalAnswered("alpha", true)
	if st, why := r.option("state"), r.reason(); st != "needs_you" || why != "stop" {
		t.Errorf("the pane after a terminal deny = %s %s, want needs_you stop", st, why)
	}
}

func TestATerminalAnswerLeavesTheStopWhileAnotherPromptIsOpenOnTheServer(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.otherOpen = []string{"req-2"}
	r.needsYou(permReason)
	r.s.TerminalAnswered("alpha", false)
	if st, why := r.option("state"), r.reason(); st != "needs_you" || why != permReason {
		t.Errorf("the pane = %s %s, want the stop left: another prompt opened before the lock", st, why)
	}
}

func TestAnAdmiralBotRepeatForASettledPromptTypesNothing(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.settled = map[string]bool{"r1:ev-1": true}
	r.needsYou(permReason)
	body := `{"card":"permission","reason":"` + permReason + `","choice":"allow","item":"r1:ev-1","stop_id":"` + r.stopID() + `"}`
	code, msg := r.postAs("work", "/answer", body)
	if code != http.StatusOK || !strings.Contains(msg, `"outcome":"answered_in_terminal"`) {
		t.Errorf("AdmiralBot's repeat = %d %s, want 200 answered_in_terminal", code, msg)
	}
	if st := r.option("state"); st != "needs_you" {
		t.Errorf("the pane's state = %q, want it unchanged: keys would have moved it on", st)
	}
}

func TestARepeatTypesNothingWhenTheReaderHasForgottenTheCall(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.needsYou(permReason)
	body := `{"card":"permission","reason":"permission:Edit","choice":"allow","item":"r1:ev-1"}`
	if code, msg := r.post(body); code != http.StatusOK {
		t.Fatalf("the first answer = %d %s", code, msg)
	}
	r.mu.Lock()
	delete(r.handles, "r1:ev-1") // the connection went: no handle, and the reader knows nothing of the call
	r.mu.Unlock()
	r.needsYou(permReason)
	code, msg := r.post(body)
	if code != http.StatusOK || !strings.Contains(msg, `"outcome":"answered_in_terminal"`) {
		t.Errorf("the repeat = %d %s, want 200 answered_in_terminal", code, msg)
	}
	if st := r.option("state"); st != "needs_you" {
		t.Errorf("the pane's state = %q, want it unchanged: keys would have moved it on", st)
	}
}

func TestARepeatOfAnItemAnsweredByKeysTypesNothing(t *testing.T) {
	t.Parallel()
	cases := map[string]func(r *serverRig){
		"after a fallback": func(r *serverRig) {
			r.outcome = conversation.AnswerOutcome{Status: conversation.CannotAnswer, Reason: "method not found"}
		},
		"with no handle": func(r *serverRig) { r.mu.Lock(); delete(r.handles, "r1:ev-1"); r.mu.Unlock() },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newServerRig(t)
			setup(r)
			r.needsYou(permReason)
			body := `{"card":"permission","reason":"` + permReason + `","choice":"allow","item":"r1:ev-1"}`
			if code, msg := r.post(body); code != http.StatusOK || !strings.Contains(msg, `"sent":"keys"`) {
				t.Fatalf("the first answer = %d %s, want 200 sent keys", code, msg)
			}
			r.mu.Lock()
			delete(r.handles, "r1:ev-1")
			r.mu.Unlock()
			r.needsYou(permReason) // another prompt now asks
			code, msg := r.post(body)
			if code != http.StatusOK || !strings.Contains(msg, `"outcome":"answered_in_terminal"`) {
				t.Errorf("the repeat = %d %s, want 200 answered_in_terminal", code, msg)
			}
			if st := r.option("state"); st != "needs_you" {
				t.Errorf("the pane's state = %q, want it unchanged: keys would have moved it on", st)
			}
		})
	}
}

func TestAnAnsweredStopIdCannotAnswerTheNextPrompt(t *testing.T) {
	t.Parallel()
	t.Run("server", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		r.otherOpen = []string{"req-2"}
		r.needsYou(permReason)
		id := r.stopID()
		if code, got := r.permission("allow", "r1:ev-1", "", id); code != http.StatusOK {
			t.Fatalf("the first answer = %d %v, want 200", code, got)
		}
		if code, got := r.permission("allow", "", "", id); code != http.StatusConflict {
			t.Errorf("the same stop_id again = %d %v, want 409", code, got)
		}
		if keys := r.keysAfter(); keys != "" {
			t.Errorf("the pane read %q, want no keys", keys)
		}
	})
	t.Run("keys", func(t *testing.T) {
		t.Parallel()
		r := newServerRig(t)
		r.otherOpen = []string{"req-1", "req-2"}
		r.needsYou(permReason)
		id := r.stopID()
		if code, got := r.permission("allow", "", "", id); code != http.StatusOK {
			t.Fatalf("the first answer = %d %v, want 200", code, got)
		}
		if code, got := r.permission("allow", "", "", id); code != http.StatusConflict {
			t.Errorf("the same stop_id again = %d %v, want 409", code, got)
		}
		if keys := r.keysAfter(); keys != "1" {
			t.Errorf("the pane read %q, want one answer", keys)
		}
		if code, got := r.permission("allow", "", "", r.stopID()); code != http.StatusOK {
			t.Errorf("the other prompt's own stop_id = %d %v, want 200", code, got)
		}
	})
}

func TestAStopRestoredAfterAKeysAnswerKeepsTheOtherPromptsOwnID(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.otherOpen = []string{"req-1", "req-2"}
	r.s.ServerOvertaken = func(string) (int64, string, bool) { return 1, "req-2", true }
	r.needsYou(permReason)
	id := r.stopID()
	r.permission("allow", "", "", id)
	next := r.stopID()
	if next == id {
		t.Fatalf("the stop id is still %q after the answer", id)
	}

	r.working() // the answered prompt's tool hook
	r.s.restoreOvertakenStops()

	if got := r.stopID(); got != next {
		t.Errorf("stop id = %q, want %q again: one prompt would alert twice", got, next)
	}
}

func TestAStopCardAnswerLeavesTheOtherPromptAStopOfItsOwn(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	r.otherOpen = []string{"req-1", "req-2"}
	r.needsYou(permReason)
	id := r.stopID()

	if err := r.answerStop(context.Background(), StopAnswer{StopID: id, Reason: permReason, Choice: "allow"}); err != nil {
		t.Fatal(err)
	}

	if state, next := r.option("state"), r.stopID(); state != "needs_you" || next == id {
		t.Errorf("pane = %s under stop %q, want the other prompt's own stop", state, next)
	}
}
