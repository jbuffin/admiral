// AdmiralBot's messages to a ship: the route, its limits and the pass that types them when the ship's turn ends.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jbuffin/admiral/internal/testexe"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/state"
)

const (
	messageLead = "[Message from AdmiralBot, not the engineer] "
	replyLine   = `Reply with: admiral message admiralbot "<your reply>"`
)

type postedMessage struct {
	fleet, session, id, text, nudge string
	at                              time.Time
}

// msgRig drives the ship saltpaw with an injected clock, recording what reaches the chat.
type msgRig struct {
	*nextRig

	mu     sync.Mutex
	now    time.Time
	posted []postedMessage

	ticks chan time.Time
	stop  context.CancelFunc
	done  chan struct{}
}

func newMsgRig(t *testing.T, n *nextRig) *msgRig {
	t.Helper()
	r := &msgRig{nextRig: n, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), ticks: make(chan time.Time)}
	n.s.messageNow = func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now }
	n.s.PostAdmiralBotMessage = func(fleet, session, id, text, nudge string, at time.Time) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.posted = append(r.posted, postedMessage{fleet, session, id, text, nudge, at})
		return nil
	}
	n.s.ticks = r.ticks
	t.Cleanup(r.halt)
	return r
}

func (r *msgRig) advance(d time.Duration) { r.mu.Lock(); defer r.mu.Unlock(); r.now = r.now.Add(d) }

func (r *msgRig) chatPosts() []postedMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]postedMessage(nil), r.posted...)
}

func (r *msgRig) run() {
	if r.stop != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan struct{})
	r.stop, r.done = cancel, done
	go func() { defer close(done); r.s.Run(ctx) }()
}

// halt stops the pass loop and returns once everything it started has ended.
func (r *msgRig) halt() {
	if r.stop == nil {
		return
	}
	r.stop()
	<-r.done
	r.stop = nil
}

// passes runs the pass loop over what is on the panes now and stops it, so "nothing was typed" is final.
func (r *msgRig) passes() {
	r.run()
	for range 3 { // a tick is taken only once the pass before it is done
		r.ticks <- time.Time{}
	}
	r.halt()
}

// until ticks the running loop until the wanted thing has happened.
func (r *msgRig) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	r.run()
	waitUntil(t, what, func() bool {
		r.ticks <- time.Time{}
		return ok()
	})
}

func (r *msgRig) post(session, body, fleet string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/ships/"+session+"/admiralbot-messages", strings.NewReader(body))
	if fleet != "" {
		req = req.WithContext(actor.WithFleet(context.Background(), fleet))
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

func (r *msgRig) send(text string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"text": text})
	return r.post("saltpaw", string(body), "work")
}

func (r *msgRig) mustSend(t *testing.T, text string) {
	t.Helper()
	if rec := r.send(text); rec.Code != http.StatusOK {
		t.Fatalf("send %q = %d %s, want 200", text, rec.Code, rec.Body)
	}
}

// statuses is each of saltpaw's messages with its status, oldest first.
func (r *msgRig) statuses() string {
	var out []string
	for _, m := range r.s.State.AdmiralBotMessages("saltpaw") {
		out = append(out, m.Text+"="+m.Status)
	}
	return strings.Join(out, " ")
}

func (r *msgRig) screen(t *testing.T) string {
	t.Helper()
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "capture-pane", "-p", "-J", "-S", "-", "-t", "saltpaw").CombinedOutput()
	if err != nil {
		t.Fatalf("capture-pane: %v: %s", err, out)
	}
	return string(out)
}

func (r *msgRig) option(t *testing.T, args ...string) {
	t.Helper()
	all := append([]string{"-S", r.s.Launcher.Socket, "set-option"}, args...)
	if out, err := exec.Command(r.s.Launcher.Tmux, all...).CombinedOutput(); err != nil {
		t.Fatalf("tmux set-option %v: %v: %s", args, err, out)
	}
	_ = r.s.Host.Sync(context.Background())
}

func (r *msgRig) answered(t *testing.T) string {
	t.Helper()
	out, _ := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "show-options", "-p", "-q", "-v", "-t", "saltpaw",
		"@admiral-"+sessionhost.OptStopAnswered).Output()
	return strings.TrimSpace(string(out))
}

// endTurn ends the turn as the Stop hook does, with a stop id of its own.
func (r *msgRig) endTurn(t *testing.T) string {
	t.Helper()
	id := sessionhost.NewStopID()
	r.option(t, "-p", "-t", "saltpaw", "@admiral-"+sessionhost.OptStopID, id)
	r.turn(t, "needs_you", "stop")
	return id
}

func (r *msgRig) wantWaitingAndUntyped(t *testing.T, text string) {
	t.Helper()
	if got, want := r.statuses(), text+"="+state.MessageWaiting; got != want {
		t.Errorf("messages = %q, want %q", got, want)
	}
	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want no message typed", got)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "resumed"); len(got) != 0 {
		t.Errorf("resumed records = %v, want none", got)
	}
}

func (r *msgRig) delivered(t *testing.T, text string) {
	t.Helper()
	r.until(t, text+" to be delivered", func() bool {
		return strings.Contains(r.statuses(), text+"="+state.MessageDelivered) &&
			strings.Contains(r.screen(t), messageLead+text)
	})
}

func TestASentMessageWaitsAndIsRecordedForTheChatWhileTheShipIsMidTurnOrAskingSomething(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, state, reason string }{
		{"mid-turn", "working", ""},
		{"waiting on a permission", "needs_you", "permission:Bash"},
		{"waiting on a question", "needs_you", "question"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newMsgRig(t, newNextRig(t))
			r.turn(t, c.state, c.reason)

			r.mustSend(t, "alpha")

			msgs := r.s.State.AdmiralBotMessages("saltpaw")
			if len(msgs) != 1 || msgs[0].Text != "alpha" || msgs[0].ID == "" || !msgs[0].At.Equal(r.now) {
				t.Fatalf("messages = %+v, want one, alpha, with an id and the time it started waiting", msgs)
			}
			want := postedMessage{"work", "saltpaw", msgs[0].ID, "alpha", "", r.now}
			if got := r.chatPosts(); len(got) != 1 || got[0].fleet != want.fleet || got[0].session != want.session ||
				got[0].id != want.id || got[0].text != want.text || got[0].nudge != want.nudge || !got[0].at.Equal(want.at) {
				t.Errorf("chat posts = %+v, want %+v", got, want)
			}
			r.passes()
			r.wantWaitingAndUntyped(t, "alpha")

			r.endTurn(t)
			r.delivered(t, "alpha")
		})
	}
}

func TestAShipIsToldAtLaunchTheSameMarkAReplyIsTypedWith(t *testing.T) {
	if mark := strings.TrimSpace(botMessageLead); !strings.Contains(launcher.MessageLines, mark) {
		t.Errorf("launcher.MessageLines = %q, want it to name %q, the mark a reply is typed with", launcher.MessageLines, mark)
	}
}

func TestAWaitingMessageIsTypedOnceWithItsReplyLineWhenTheTurnEnds(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")

	stop := r.endTurn(t)
	r.delivered(t, "alpha")
	r.passes()

	got := r.screen(t)
	if n := strings.Count(got, messageLead+"alpha"); n != 1 {
		t.Errorf("the message is on the pane %d times, want once: %q", n, got)
	}
	if lead, reply := strings.Index(got, messageLead+"alpha"), strings.Index(got, replyLine); reply <= lead {
		t.Errorf("pane = %q, want %q on a line after the message", got, replyLine)
	}
	r.s.Outcomes.Close() // records are written on its own goroutine
	records := outcomeLines(t, r.home, "saltpaw", "resumed")
	if len(records) != 1 || records[0]["via"] != "admiralbot" {
		t.Errorf("resumed records = %v, want one via admiralbot", records)
	}
	if got, want := r.answered(t), stop+" admiralbot"; got != want {
		t.Errorf("@admiral-stop-answered = %q, want %q", got, want)
	}
}

func TestOneWaitingMessageIsTypedPerEndedTurnOldestFirst(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	for _, text := range []string{"alpha", "beta", "gamma"} {
		r.mustSend(t, text)
	}

	r.endTurn(t)
	r.delivered(t, "alpha")
	r.passes() // more passes over the same, now answered, stop

	want := "alpha=delivered beta=waiting gamma=waiting"
	if got := r.statuses(); got != want {
		t.Fatalf("messages = %q, want %q", got, want)
	}
	if got := r.screen(t); strings.Contains(got, messageLead+"beta") {
		t.Errorf("pane = %q, want beta to wait for the next ended turn", got)
	}

	r.turn(t, "working", "")
	r.endTurn(t)
	r.delivered(t, "beta")
	r.passes()
	if got, want := r.statuses(), "alpha=delivered beta=delivered gamma=waiting"; got != want {
		t.Errorf("messages = %q, want %q", got, want)
	}
	r.s.Outcomes.Close() // records are written on its own goroutine
	if got := outcomeLines(t, r.home, "saltpaw", "resumed"); len(got) != 2 {
		t.Errorf("resumed records = %v, want two", got)
	}
}

func TestAMessageThatCannotBeTypedKeepsWaitingAndLeavesTheStopUnanswered(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")

	// A tmux that refuses to paste while the flag file is there.
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	flag, tried, wrapper := filepath.Join(dir, "refuse"), filepath.Join(dir, "tried"), filepath.Join(dir, "tmux")
	script := "#!/bin/sh\nfor a; do case \"$a\" in load-buffer|paste-buffer|send-keys) if [ -e '" + flag +
		"' ]; then : > '" + tried + "'; echo refused >&2; exit 1; fi;; esac; done\nexec '" + real + "' \"$@\"\n"
	testexe.Write(t, wrapper, script)
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h := newTestHost(wrapper, r.s.Launcher.Socket)
	tmuxtest.Go(t, h.Run)
	<-h.Ready()
	r.s.Host = h

	r.endTurn(t)
	r.until(t, "the pass to try typing", func() bool { _, err := os.Stat(tried); return err == nil })
	r.halt()

	r.wantWaitingAndUntyped(t, "alpha")
	if got := r.answered(t); got != "" {
		t.Errorf("@admiral-stop-answered = %q after nothing was typed, want none", got)
	}

	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	r.delivered(t, "alpha")
}

func TestAMessageWaitsWhileTheShipIsBeingReturned(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	r.option(t, "-t", "=saltpaw:", "@admiral-"+sessionhost.OptReturning, "queued")

	r.endTurn(t)
	prompt, _, _ := strings.Cut(ReturnPrompt, "\n")
	r.until(t, "the return prompt", func() bool { return strings.Contains(r.screen(t), prompt) })
	r.halt()

	r.wantWaitingAndUntypedExceptRecords(t, "alpha")
}

// wantWaitingAndUntypedExceptRecords is for a skip where another step records its own events.
func (r *msgRig) wantWaitingAndUntypedExceptRecords(t *testing.T, text string) {
	t.Helper()
	if got, want := r.statuses(), text+"="+state.MessageWaiting; got != want {
		t.Errorf("messages = %q, want %q", got, want)
	}
	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want no message typed", got)
	}
}

func TestAMessageWaitsWhileTheShipIsBeingHandedToCommodore(t *testing.T) {
	t.Parallel()
	h := newHandRig(t)
	r := newMsgRig(t, h.nextRig)
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	if rec := h.hand("saltpaw", `{"kind":"other","text":"carry on"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("hand = %d %s, want 202", rec.Code, rec.Body)
	}

	r.endTurn(t)
	r.until(t, "the hand prompt", func() bool { return strings.Contains(r.screen(t), "/ships/saltpaw/") })
	r.halt()

	r.wantWaitingAndUntypedExceptRecords(t, "alpha")
}

func TestAMessageWaitsWhileAnInboxResumeIsPendingForTheShip(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	if _, err := r.s.State.QueueResume("k1", "saltpaw", "the engineer's answer"); err != nil {
		t.Fatal(err)
	}

	r.endTurn(t)
	r.passes()
	r.wantWaitingAndUntyped(t, "alpha")

	if err := r.s.State.FinishResume("k1"); err != nil {
		t.Fatal(err)
	}
	r.delivered(t, "alpha")
}

func TestAMessageIsNotTypedIntoAScoutThatIsStoppedForEndingItsTurn(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	r.option(t, "-t", "=saltpaw:", "@admiral-scout", "1")

	r.endTurn(t)
	r.until(t, "the scout to be stopped", func() bool { return len(outcomeLines(t, r.home, "saltpaw", "ended")) == 1 })
	r.halt()

	if got := r.statuses(); strings.Contains(got, "="+state.MessageDelivered) {
		t.Errorf("messages = %q, want alpha not delivered", got)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "resumed"); len(got) != 0 {
		t.Errorf("resumed records = %v, want none", got)
	}
}

func TestAMessageWaitsForTheNextTurnWhenTheShipIsToldToResolveItsConflicts(t *testing.T) {
	t.Parallel()
	l := newLiveRig(t, false)
	l.gh.pollGitHub.set(livePR7, conflictingStatus())
	r := newMsgRig(t, l.nextRig)
	r.run()
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	l.writeReport(t, "done", livePR7)
	r.until(t, "GitHub to confirm the PR", func() bool { s, _, _ := l.wire(t); return len(s.OpenPRs) == 1 })

	r.endTurn(t)
	r.until(t, "the resolve prompt", func() bool { return strings.Contains(r.screen(t), livePR7) })
	r.halt()
	r.wantWaitingAndUntypedExceptRecords(t, "alpha")

	l.writeReport(t, "partial", livePR7)
	r.turn(t, "working", "")
	r.endTurn(t)
	r.delivered(t, "alpha")
}

func TestAMessageToAShipThatMoorsOnItsEndedTurnIsMarkedUndelivered(t *testing.T) {
	t.Parallel()
	l := newLiveRig(t, false)
	r := newMsgRig(t, l.nextRig)
	r.run()
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	l.writeReport(t, "done", livePR7)
	r.until(t, "GitHub to confirm the PR", func() bool { s, _, _ := l.wire(t); return len(s.OpenPRs) == 1 })

	r.endTurn(t)
	r.until(t, "the ship to moor and the message to be undelivered", func() bool {
		_, err := os.Stat(l.mooredFile())
		return err == nil && r.statuses() == "alpha="+state.MessageUndelivered
	})
	if got := outcomeLines(t, r.home, "saltpaw", "resumed"); len(got) != 0 {
		t.Errorf("resumed records = %v, want none", got)
	}
}

// exitHarness ends the ship's harness with a code, leaving its pane dead.
func (r *msgRig) exitHarness(t *testing.T, code int, want string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte(strconv.Itoa(code)), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the ship to be "+want, func() bool {
		_ = r.s.Host.Sync(context.Background())
		for _, sess := range r.s.sessions() {
			if sess.Name == "saltpaw" {
				return status(sess, time.Now()) == want
			}
		}
		return false
	})
}

func TestAnAnchoredOrSailingOffShipRefusesAMessageAndLeavesItsWaitingOnesUndelivered(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		status string
		code   int
	}{{StatusAnchored, 1}, {StatusSailingOff, 0}} {
		t.Run(c.status, func(t *testing.T) {
			t.Parallel()
			r := newMsgRig(t, newNextRig(t))
			r.turn(t, "working", "")
			r.mustSend(t, "alpha")

			r.exitHarness(t, c.code, c.status)

			msg := wantError(t, r.send("beta"), http.StatusConflict, c.status)
			if !strings.Contains(msg, "wake_ship") {
				t.Errorf("error %q, want it to say to use wake_ship instead", msg)
			}
			r.until(t, "alpha to be undelivered", func() bool { return r.statuses() == "alpha="+state.MessageUndelivered })
			r.halt()
			r.s.Outcomes.Close()
			if got := outcomeLines(t, r.home, "saltpaw", "resumed"); len(got) != 0 {
				t.Errorf("resumed records = %v, want none", got)
			}
		})
	}
}

func TestAGoneShipsSettledMessageIsKeptUntilItIsADayOld(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	if err := r.s.State.AddAdmiralBotMessage("saltpaw", "work", "botmsg:one", "alpha", r.now); err != nil {
		t.Fatal(err)
	}
	if err := r.s.State.SettleAdmiralBotMessage("saltpaw", "botmsg:one", state.MessageDelivered); err != nil {
		t.Fatal(err)
	}
	r.s.dropLaunch("saltpaw") // a ship that ended has no record; one with a record is running or lost
	kept := "alpha=" + state.MessageDelivered
	pass := func(after time.Duration, want string) {
		t.Helper()
		r.advance(after)
		r.s.mu.Lock()
		launches := r.s.launches // keepShips does nothing for a stale count
		r.s.mu.Unlock()
		r.s.keepShips(map[string]bool{}, launches, true) // no ship is left
		if got := r.statuses(); got != want {
			t.Errorf("messages = %q, want %q", got, want)
		}
	}

	pass(0, kept)
	pass(23*time.Hour, kept)
	pass(2*time.Hour, "")
}

func TestSendingToAShipThatIsNotRunningOrUnknownIsRefused(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Saltpaw", "work", prSeven)
	send := func(session, text string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequest("POST", "/api/ships/"+session+"/admiralbot-messages", strings.NewReader(string(body))).
			WithContext(actor.WithFleet(context.Background(), "work"))
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		return rec
	}

	msg := wantError(t, send(session, "go"), http.StatusConflict, "a moored ship")
	if !strings.Contains(msg, "wake_ship") {
		t.Errorf("error %q, want it to say to use wake_ship instead", msg)
	}
	wantError(t, send("nosuchship", "go"), http.StatusNotFound, "an unknown ship")
	// The text is judged before the ship is looked up.
	wantError(t, send(session, "/compact"), http.StatusBadRequest, "a harness command for a moored ship")
	wantError(t, send("nosuchship", "fix\x01it"), http.StatusBadRequest, "a control character for an unknown ship")
}

func TestSendingTextThatCannotBeTypedAtAPromptIsRefused(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	for name, text := range map[string]string{
		"a control character": "fix\x01it",
		"only whitespace":     "  \n ",
		"over the paste cap":  strings.Repeat("x", sessionhost.MaxPaste+1),
		"a slash command":     "/compact",
		"an indented slash":   "  /clear",
		"a shell command":     "!rm -rf x",
		"a leading blank":     "\n!ls",
	} {
		wantError(t, r.send(text), http.StatusBadRequest, name)
	}
	if got := r.statuses(); got != "" || len(r.chatPosts()) != 0 {
		t.Errorf("messages = %q, chat posts = %v, want none for refused text", got, r.chatPosts())
	}
	r.mustSend(t, "edit a/b.go")
}

func TestHiddenCharactersAreDroppedFromAMessageBeforeItIsStoredShownOrTyped(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	// Zero-width, bidi, C1, a byte order mark, a line separator and a tag character.
	r.mustSend(t, "re\U0000200bbase\U0000202e on\U0000009b ma\U0000feffin\U00002028\U000e0041 now\nthen push")

	want := "rebase on main  now\nthen push"
	if got := r.chatPosts(); len(got) != 1 || got[0].text != want {
		t.Errorf("chat posts = %+v, want the text %+q", got, want)
	}
	r.endTurn(t)
	r.until(t, "the message to be delivered", func() bool {
		return strings.Contains(r.statuses(), "="+state.MessageDelivered) && strings.Contains(r.screen(t), messageLead+"rebase on main  now")
	})
}

func TestAMessageIsJudgedAsItWillBeTyped(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	for name, text := range map[string]string{
		"only hidden characters":    "\U0000200b\U00002066\U0000feff",
		"a hidden slash command":    "\U0000200b/compact",
		"a hidden shell command":    "\U000e0041!rm -rf x",
		"a hidden leading new line": "\U00002060\n!ls",
	} {
		wantError(t, r.send(text), http.StatusBadRequest, name)
	}
	if got := r.statuses(); got != "" || len(r.chatPosts()) != 0 {
		t.Errorf("messages = %q, chat posts = %v, want none for refused text", got, r.chatPosts())
	}
	// Hidden characters don't count toward the paste cap.
	r.mustSend(t, strings.Repeat("x", sessionhost.MaxPaste)+"\U0000200b")
}

// settle takes the waiting messages out of the waiting cap, as delivering them does.
func (r *msgRig) settle(t *testing.T) {
	t.Helper()
	for _, m := range r.s.State.AdmiralBotMessages("saltpaw") {
		if err := r.s.State.SettleAdmiralBotMessage("saltpaw", m.ID, state.MessageDelivered); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAFourthMessageWaitingForOneShipIsRefusedUntilOneIsDelivered(t *testing.T) {
	t.Parallel()
	n := newNextRig(t)
	if _, lerr := n.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: n.checkout, Model: "opus", Name: "Brinepup",
		Session: "brinepup", Prompt: "go", Skill: launcher.Skill{Kind: "none"}}); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	n.started(t, 2)
	r := newMsgRig(t, n)
	r.turn(t, "working", "")
	for _, text := range []string{"one", "two", "three"} {
		r.mustSend(t, text)
	}

	msg := wantError(t, r.send("four"), http.StatusTooManyRequests, "a fourth waiting message")
	if !strings.Contains(msg, "try again") {
		t.Errorf("error %q, want it to say when to try again", msg)
	}
	if got := len(r.s.State.AdmiralBotMessages("saltpaw")); got != 3 || len(r.chatPosts()) != 3 {
		t.Errorf("%d messages, %d chat posts, want 3 of each", got, len(r.chatPosts()))
	}
	if rec := r.post("brinepup", `{"text":"hello"}`, "work"); rec.Code != http.StatusOK {
		t.Errorf("send to another ship = %d %s, want 200: the cap is per ship", rec.Code, rec.Body)
	}

	r.settle(t)
	r.mustSend(t, "four")
}

func TestAShipGetsAtMostTenMessagesInAnyHour(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	send := func(text string) {
		t.Helper()
		r.mustSend(t, text)
		r.settle(t)
	}
	send("first")
	r.advance(30 * time.Minute)
	for i := range 9 {
		send("m" + strconv.Itoa(i))
	}

	r.advance(29 * time.Minute) // 59 minutes after the first
	msg := wantError(t, r.send("eleventh"), http.StatusTooManyRequests, "an eleventh message in an hour")
	if !strings.Contains(msg, "try again") {
		t.Errorf("error %q, want it to say when to try again", msg)
	}

	r.advance(2 * time.Minute) // the first has left the window, the other nine have not
	send("eleventh")
	wantError(t, r.send("twelfth"), http.StatusTooManyRequests, "the window moves; it does not reset")

	r.advance(time.Hour)
	send("twelfth")
}

// sendIn posts to saltpaw with a context of the caller's making.
func (r *msgRig) sendIn(ctx context.Context, text string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"text": text})
	req := httptest.NewRequest("POST", "/api/ships/saltpaw/admiralbot-messages", strings.NewReader(string(body))).WithContext(ctx)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

// wantNothingSent is that no message was stored, posted or counted toward the hour.
func (r *msgRig) wantNothingSent(t *testing.T) {
	t.Helper()
	r.s.msgMu.Lock()
	slots := len(r.s.msgSent["work/saltpaw"])
	r.s.msgMu.Unlock()
	if got := r.statuses(); got != "" || len(r.chatPosts()) != 0 || slots != 0 {
		t.Errorf("messages = %q, chat posts = %v, slots spent = %d, want nothing sent", got, r.chatPosts(), slots)
	}
}

func TestOnlyAdmiralBotMaySendAShipAMessage(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")

	wantError(t, r.sendIn(context.Background(), "go"), http.StatusForbidden, "a request with no actor")

	r.wantNothingSent(t)
}

func TestATurnThatMayOnlyAnswerReachesTheSameVoyageAndNoOther(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	sess, ok := r.s.find("saltpaw")
	if !ok {
		t.Fatal("no ship saltpaw")
	}
	first := r.s.ship(sess).FirstLaunched
	if first == "" {
		t.Fatal("saltpaw has no first launch time, so no voyage can match")
	}
	answering := func(first string) context.Context {
		return actor.WithAnswerable(actor.WithFleet(context.Background(), "work"), actor.ShipRef{Session: "saltpaw", FirstLaunched: first})
	}

	wantError(t, r.sendIn(answering("2020-01-01T00:00:00Z"), "go"), http.StatusForbidden, "a relaunched ship of the same name")
	wantError(t, r.sendIn(answering(""), "go"), http.StatusForbidden, "a sender with no first launch time")
	r.wantNothingSent(t)

	if rec := r.sendIn(answering(first), "go"); rec.Code != http.StatusOK {
		t.Errorf("answer to the sending voyage = %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestAScoutTakesNoMessage(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.option(t, "-t", "=saltpaw:", "@admiral-scout", "1")

	if msg := wantError(t, r.send("go"), http.StatusConflict, "a scout"); !strings.Contains(msg, "scout") {
		t.Errorf("error %q, want it to say the ship is a scout", msg)
	}

	r.wantNothingSent(t)
}

func TestAShipWithNoFleetTakesNoMessage(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.option(t, "-u", "-t", "=saltpaw:", "@admiral-fleet")

	if msg := wantError(t, r.send("go"), http.StatusForbidden, "a ship with no fleet"); !strings.Contains(msg, "fleet") {
		t.Errorf("error %q, want it to say the ship has no fleet", msg)
	}

	r.wantNothingSent(t)
}

func TestAMessageTheChatCannotTakeIsNeverTypedKeptOrCounted(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	stop := r.endTurn(t)
	r.s.PostAdmiralBotMessage = func(string, string, string, string, string, time.Time) error {
		r.passes() // the ship's turn has ended: a pass may run while the chat is being written
		return errors.New("the disk is full")
	}

	wantError(t, r.send("go"), http.StatusInternalServerError, "a message the chat can't take")

	r.passes()
	r.wantNothingSent(t)
	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want a refused message never typed", got)
	}
	if got := r.answered(t); strings.Contains(got, stop) {
		t.Errorf("@admiral-stop-answered = %q, want the stop left unanswered", got)
	}
}

func TestAMessageWhoseDeliveryCannotBeSavedIsNotTyped(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	stop := r.endTurn(t)
	if err := testexe.ChmodDir(r.home, 0o500); err != nil { // state.json can't be replaced
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(r.home, 0o700) })

	r.passes()

	r.wantWaitingAndUntyped(t, "alpha")
	if got := r.answered(t); strings.Contains(got, stop) {
		t.Errorf("@admiral-stop-answered = %q after nothing was typed, want the stop left unanswered", got)
	}
	if err := testexe.ChmodDir(r.home, 0o700); err != nil {
		t.Fatal(err)
	}
	r.delivered(t, "alpha")
}

// A crash from the paste on must not type the message again.
func TestAMessageIsSavedAsDeliveredBeforeItIsTyped(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")

	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	atPaste, wrapper := filepath.Join(dir, "state-at-paste"), filepath.Join(dir, "tmux")
	script := "#!/bin/sh\nfor a; do case \"$a\" in paste-buffer) cp '" + filepath.Join(r.home, state.FileName) +
		"' '" + atPaste + "';; esac; done\nexec '" + real + "' \"$@\"\n"
	testexe.Write(t, wrapper, script)
	h := newTestHost(wrapper, r.s.Launcher.Socket)
	tmuxtest.Go(t, h.Run)
	<-h.Ready()
	r.s.Host = h

	r.endTurn(t)
	r.delivered(t, "alpha")
	r.halt()

	saved, err := os.ReadFile(atPaste)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Dir(writeFile(t, state.FileName, saved)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if got := st.AdmiralBotMessages("saltpaw"); len(got) != 1 || got[0].Status != state.MessageDelivered {
		t.Errorf("saved as the paste began: %+v, want the message already delivered", got)
	}
}

// writeFile puts data in a file of that name in a fresh temp directory.
func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Nothing tries to moor on that report again, so the message would otherwise wait for ever.
func TestAMessageIsTypedIntoAShipWhoseMoorRecordCannotBeWritten(t *testing.T) {
	t.Parallel()
	l := newLiveRig(t, false)
	r := newMsgRig(t, l.nextRig)
	moored := filepath.Dir(l.mooredFile())
	if err := os.MkdirAll(moored, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testexe.ChmodDir(moored, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(moored, 0o700) })
	r.run()
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	l.writeReport(t, "done", livePR7)
	r.until(t, "GitHub to confirm the PR", func() bool { s, _, _ := l.wire(t); return len(s.OpenPRs) == 1 })

	r.endTurn(t)
	r.delivered(t, "alpha")
}

// The chat is told when a message leaves waiting, so an open window does not go on showing it as waiting.
func TestTheChatIsToldWhenAMessageIsDeliveredOrWillNeverBe(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	told := make(chan string, 8)
	r.s.OnMessageStatus = func(fleet string) { told <- fleet + " " + r.statuses() }
	r.turn(t, "working", "")
	r.mustSend(t, "alpha")
	want := func(what string) {
		t.Helper()
		select {
		case got := <-told:
			if got != what {
				t.Errorf("the chat was told with %q, want %q", got, what)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the chat was never told of %q", what)
		}
	}

	r.endTurn(t)
	r.delivered(t, "alpha")
	r.halt()
	want("work alpha=delivered")

	r.turn(t, "working", "")
	r.mustSend(t, "bravo")
	r.exitHarness(t, 1, StatusAnchored)
	r.until(t, "bravo to be undelivered", func() bool { return strings.Contains(r.statuses(), "bravo="+state.MessageUndelivered) })
	want("work alpha=delivered bravo=undelivered")
}
