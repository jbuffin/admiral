package ships

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const hookStop = "0123456789abcdef"

func (p *transcriptPane) standing() (state, reason, id string) {
	return p.option("state"), p.option("reason"), p.option(sessionhost.OptStopID)
}

// hook writes what a hook that says working writes, then runs the pass.
func (p *transcriptPane) beside() {
	p.set("state", "working")
	p.set("reason", "")
	p.set(sessionhost.OptStopID, "")
	if err := p.s.Host.Sync(p.t.Context()); err != nil {
		p.t.Fatal(err)
	}
	p.s.settleGonePrompts()
}

func (p *transcriptPane) wantWaiting(reason, id string) {
	p.t.Helper()
	if s, r, got := p.standing(); s != "needs_you" || r != reason || got != id {
		p.t.Errorf("%s %q stop %q, want needs_you %q stop %q", s, r, got, reason, id)
	}
}

func TestAKeyAtATerminalCopilotPromptLeavesItNeedingYou(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{permReason, "question"} {
		p := newTranscriptPane(t)
		p.passOver("needs_you", reason, 1000, conversation.Prompts{})
		if _, err := p.s.InputSeen("alpha"); err != nil {
			t.Fatal(err)
		}
		p.wantWaiting(reason, hookStop)
	}
}

func TestAnOpenTerminalPromptOutlastsAHookThatSaysSomethingElse(t *testing.T) {
	t.Parallel()
	open := asked("r1")
	for name, c := range map[string]struct{ state, reason string }{
		"a tool beside it":                 {"working", ""},
		"the lead's turn under a subagent": {"needs_you", "stop"},
	} {
		p := newTranscriptPane(t)
		p.passOver("needs_you", permReason, 1000, open)
		p.set("state", c.state)
		p.set("reason", c.reason)
		if err := p.s.Host.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.s.settleGonePrompts()
		t.Log(name)
		p.wantWaiting(permReason, hookStop)
	}
}

func TestATerminalPromptIsRaisedWhenNoStampStands(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("working", "", 0, asked("r1"))
	if s, r, id := p.standing(); s != "needs_you" || r != permReason || id == hookStop || id == "" {
		t.Errorf("%s %q stop %q, want a permission stop of its own", s, r, id)
	}
}

func TestASecondTerminalPromptBehindTheFirstIsAStopOfItsOwn(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, asked("r1", "r2"))
	p.wantWaiting(permReason, hookStop)
	p.open = asked("r2")
	p.s.settleGonePrompts()
	s, _, next := p.standing()
	if s != "needs_you" || next == hookStop || next == "" {
		t.Fatalf("%s stop %q after the front prompt ended, want needs_you under a new one", s, next)
	}
	p.beside()
	p.wantWaiting(permReason, next)
}

func TestAnUnreadTranscriptKeepsTheTerminalPromptAHookRaised(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, conversation.Prompts{})
	p.beside()
	p.wantWaiting(permReason, hookStop)

	// Neither the engineer's next message nor the turn's end says the prompt was answered.
	p.set(sessionhost.OptRaised, "")
	p.beside()
	p.wantWaiting(permReason, hookStop)
	p.turnEnded()
	p.wantWaiting(permReason, hookStop)
	p.restart()
	p.beside()
	p.wantWaiting(permReason, hookStop)

	p.open = conversation.Prompts{Known: true}
	p.s.settleGonePrompts()
	if s, r, _ := p.standing(); s != "needs_you" || r != "stop" {
		t.Errorf("%s %q once a read showed nothing open, want needs_you stop", s, r)
	}
	if got := p.listed().Terminal; got != nil {
		t.Errorf("terminal = %+v, want none", got)
	}
}

func TestATerminalPromptOpenAtARestartKeepsItsStop(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, asked("r1"))
	p.wantWaiting(permReason, hookStop)
}

// The order a real Copilot wrote them in when one step asked a question and ran a command.
func TestAPermissionRaisedWithAQuestionIsNamedAndAlertedFirst(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	const raised = 1000
	question := conversation.Prompts{Known: true, Question: raised - 5}
	p.passOver("needs_you", "question", raised, question)
	p.wantWaiting("question", hookStop)

	both := asked("r1")
	both.Question = raised - 5
	p.open = both
	p.s.settleGonePrompts()
	s, r, approval := p.standing()
	if s != "needs_you" || r != permReason || approval == hookStop {
		t.Fatalf("%s %q stop %q with a permission beside the question, want the permission under a new stop", s, r, approval)
	}
	p.s.settleGonePrompts()
	p.wantWaiting(permReason, approval)

	p.open = conversation.Prompts{Known: true, Ended: raised + 5, Question: raised - 5}
	p.s.settleGonePrompts()
	if s, r, id := p.standing(); s != "needs_you" || r != "question" || id == approval {
		t.Errorf("%s %q stop %q once it was allowed, want the question under a stop of its own", s, r, id)
	}
}

// The question's line is logged before its permission's, and its alert can go out before any pass looks.
func TestAPermissionFirstSeenBesideAQuestionsStopGetsItsOwn(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"question", "notification:elicitation_dialog"} {
		p := newTranscriptPane(t)
		both := asked("r1")
		both.Question = 995
		p.passOver("needs_you", reason, 1000, both)
		s, r, approval := p.standing()
		if s != "needs_you" || r != permReason || approval == hookStop || approval == "" {
			t.Fatalf("%s: %s %q stop %q, want the permission under a new stop", reason, s, r, approval)
		}
		if got := p.listed(); got.Terminal == nil || !got.Terminal.Permission || got.StopID != approval {
			t.Errorf("%s: listed %+v stop %q, want the approval", reason, got.Terminal, got.StopID)
		}
		p.s.settleGonePrompts()
		p.wantWaiting(permReason, approval)
	}
}

// The approval is settled first, then the question's hook rewrites the pane with its own reason and stop.
func TestAQuestionsHookAfterAPermissionLeavesThePermissionNamed(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, asked("r1"))
	_, _, first := p.standing()
	p.set("reason", "question")
	p.set(sessionhost.OptStopID, "fedcba9876543210")
	if err := p.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.open.Question = 995
	if got := p.listed(); got.StopID == first {
		t.Errorf("listed stop %q beside reason %q, want no alerted stop on another reason", got.StopID, got.Reason)
	}
	p.s.settleGonePrompts()
	_, r, stop := p.standing()
	if r != permReason || stop == "" || stop == first {
		t.Fatalf("%q stop %q, want the permission under a new stop", r, stop)
	}
	if got := p.listed(); got.Terminal == nil || !got.Terminal.Permission || got.StopID != stop {
		t.Errorf("listed %+v stop %q, want the approval", got.Terminal, got.StopID)
	}
	p.s.settleGonePrompts()
	p.wantWaiting(permReason, stop)
}

// gatedHost runs gate around a pass's conditional write, and refuses the write when gate says so.
type gatedHost struct {
	sessionhost.SessionHost
	gate func(written bool) (fail bool)
}

func (h gatedHost) SetPaneOptionsIf(ctx context.Context, pane sessionhost.PaneID, held map[string]string, opts []sessionhost.Option) (bool, error) {
	if h.gate(false) {
		return false, nil
	}
	wrote, err := h.SessionHost.SetPaneOptionsIf(ctx, pane, held, opts)
	if h.gate(true) {
		return false, errors.New("the reply was lost")
	}
	return wrote, err
}

// A watcher may list between a pass's decision and its write, and alerts each stop once.
func TestAStopIsNeverListedWithAnotherWaitsReason(t *testing.T) {
	t.Parallel()
	for _, refused := range []bool{false, true} {
		p := newTranscriptPane(t)
		p.needsYou("question")
		host := p.s.Host
		var before, between []Ship
		p.s.Host = gatedHost{host, func(written bool) bool {
			if written {
				between = append(between, p.listed())
			} else {
				before = append(before, p.listed())
			}
			return refused
		}}
		both := asked("r1")
		both.Question = 995
		p.passOver("needs_you", "question", 1000, both)
		if len(before) != 1 {
			t.Fatalf("gate ran %d times", len(before))
		}
		if sh := before[0]; sh.Reason != "question" || sh.StopID != hookStop {
			t.Errorf("before the write: %q stop %q, want the question's", sh.Reason, sh.StopID)
		}
		for _, sh := range between {
			if sh.Terminal == nil || sh.Terminal.Permission != permissionReason(sh.Reason) || sh.Reason == "question" && sh.StopID != "" && sh.StopID != hookStop {
				t.Errorf("after the write: %q %+v stop %q", sh.Reason, sh.Terminal, sh.StopID)
			}
		}
		p.s.Host = host
		if sh := p.listed(); refused && (sh.Reason != "question" || sh.StopID != hookStop || sh.Terminal.Permission) {
			t.Errorf("after a refused write: %q %+v stop %q", sh.Reason, sh.Terminal, sh.StopID)
		}
	}
}

func (p *transcriptPane) listed() Ship {
	p.t.Helper()
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
	for _, sh := range p.s.List() {
		if sh.Session == "alpha" {
			return sh
		}
	}
	p.t.Fatal("the ship is not listed")
	return Ship{}
}

func TestAWaitingTerminalPromptIsListedWithWhatItAsks(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, conversation.Prompts{Known: true, Open: []conversation.Prompt{
		{Request: "r1", Ask: "https://example.test/a"}, {Request: "r2", Ask: "notes.txt"}},
		Question: 1500, Asking: "Which one?", Choices: []string{"a", "b"}})
	got := p.listed().Terminal
	if got == nil || !got.Permission || !slices.Equal(got.Asks, []string{"https://example.test/a", "notes.txt"}) || got.Question != "Which one?" || !slices.Equal(got.Choices, []string{"a", "b"}) {
		t.Fatalf("terminal = %+v", got)
	}

	p.open = conversation.Prompts{Known: true, Answered: 3000, Ended: 3000, Went: true}
	p.s.settleGonePrompts()
	if sh := p.listed(); sh.Terminal != nil {
		t.Errorf("terminal = %+v on a %s ship, want none once the prompts ended", sh.Terminal, sh.Status)
	}
}

func TestAHookRaisedPromptIsListedAsWaitingInTheTerminalBeforeTheTranscriptShowsIt(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", "question", 1000, conversation.Prompts{})
	if got := p.listed().Terminal; got == nil || got.Permission || got.Question != "" {
		t.Errorf("terminal = %+v, want one with nothing known about it", got)
	}
}

func TestACopilotBoatWaitingInItsTerminalIsListedSo(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.boat("needs_you", permReason)
	p.open = asked("r1")
	p.s.settleGonePrompts()
	sh := p.listed()
	if len(sh.Crew) != 1 {
		t.Fatalf("crew = %+v", sh.Crew)
	}
	if b := sh.Crew[0]; b.Terminal == nil || !b.Terminal.Permission || b.StopID == "" || !slices.Equal(b.Terminal.Asks, []string{askedCommand}) {
		t.Errorf("boat terminal = %+v, stop %q", b.Terminal, b.StopID)
	}
}

func (p *transcriptPane) interrupt() (int, string) {
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/interrupt", nil))
	return rec.Code, rec.Body.String()
}

// Esc rejects an open permission, so it is sent only when no prompt can be open.
func TestInterruptPressesNoEscWhileATerminalPromptCouldBeOpen(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	idle := conversation.Prompts{Known: true}
	for name, c := range map[string]struct {
		state, reason string
		prompts       conversation.Prompts
	}{
		"the pane waits on one":        {"needs_you", permReason, idle},
		"a permission beside work":     {"working", "", asked("r1")},
		"a question beside work":       {"working", "", conversation.Prompts{Known: true, Question: 5}},
		"the transcript can't be read": {"working", "", conversation.Prompts{}},
	} {
		p.set("state", c.state)
		p.set("reason", c.reason)
		if err := p.s.Host.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.open = c.prompts
		if code, body := p.interrupt(); code != http.StatusConflict || !strings.Contains(body, `"code":"answer_in_terminal"`) {
			t.Errorf("%s: interrupt = %d %s, want 409 answer_in_terminal", name, code, body)
		}
	}
	p.holdSent("")

	p.set("state", "working")
	p.set("reason", "")
	p.open = idle
	box, err := os.ReadFile("../keymap/testdata/copilot/box-working-empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.screen = string(box)
	if code, body := p.interrupt(); code != http.StatusOK {
		t.Fatalf("interrupt with nothing open = %d %s, want 200", code, body)
	}
	if got := p.sentWith("\x1b"); got != "\x1b" {
		t.Errorf("the pane read %q, want one Esc", got)
	}
}

// promptsThrough is what a real reader makes of a recording's first n lines.
func promptsThrough(t *testing.T, name string, n int, more ...string) conversation.Prompts {
	t.Helper()
	data, err := os.ReadFile("../conversation/testdata/" + name + ".events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := append(strings.Split(strings.TrimSpace(string(data)), "\n")[:n], more...)
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	got, err := conversation.NewWholeReader(conversation.Options{Harness: "copilot"}).Prompts(f)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestASubagentsTerminalPromptNeedsTheEngineer(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("working", "", 0, promptsThrough(t, "copilot-subagent-prompt", 6))
	if s, r, id := p.standing(); s != "needs_you" || r != permReason || id == "" {
		t.Errorf("%s %q stop %q, want a permission stop", s, r, id)
	}
	if got := p.listed().Terminal; got == nil || !got.Permission || len(got.Asks) != 1 {
		t.Errorf("terminal = %+v, want the subagent's command", got)
	}
}

func TestABackgroundSubagentsTerminalPromptOutlastsTheLeadsHooks(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	// The lead's own prompt has been refused; the background subagent's is open.
	p.passOver("needs_you", permReason, 1000, promptsThrough(t, "copilot-no-background-subagent", 11))
	_, _, id := p.standing()
	p.beside()
	p.wantWaiting(permReason, id)
	p.set("reason", "stop")
	p.set(sessionhost.OptStopID, "fedcba9876543210")
	if err := p.s.Host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.s.settleGonePrompts()
	p.wantWaiting(permReason, id)
}

func TestACopilotPromptAfterAnUndoIsAStopOfItsOwn(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, promptsThrough(t, "copilot-no-background-subagent", 6))
	_, _, first := p.standing()
	rewind := `{"type":"session.info","data":{"infoType":"rewind"},"id":"6caffa35-2fa8-47e9-8d46-82e53b717464","timestamp":"2026-12-27T17:02:33.671Z"}`
	again := `{"type":"permission.requested","data":{"requestId":"after-undo","permissionRequest":{"kind":"shell","toolCallId":"toolu_after","fullCommandText":"ls"}},"id":"8f1d","timestamp":"2026-12-27T17:03:00.000Z"}`
	p.open = promptsThrough(t, "copilot-no-background-subagent", 6, rewind, again)
	p.s.settleGonePrompts()
	s, r, id := p.standing()
	if s != "needs_you" || r != permReason || id == first || id == "" {
		t.Errorf("%s %q stop %q, want a permission stop other than %q", s, r, id, first)
	}
}

func TestACopilotBoatsQuestionIsListedAsWaitingInItsTerminal(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.boat("needs_you", "question")
	if out, err := exec.Command(p.tmux, "-S", p.sock, "set-option", "-p", "-t", "=alpha:mate", "@admiral-"+sessionhost.OptRaised, "1000").CombinedOutput(); err != nil {
		t.Fatalf("stamp: %v: %s", err, out)
	}
	if err := p.s.Host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.open = conversation.Prompts{Known: true, Question: 995, Asking: "Which one?"}
	p.s.settleGonePrompts()
	sh := p.listed()
	if len(sh.Crew) != 1 {
		t.Fatalf("crew = %+v", sh.Crew)
	}
	if b := sh.Crew[0]; b.Terminal == nil || b.Terminal.Permission || b.Terminal.Question != "Which one?" || b.StopID == "" {
		t.Errorf("boat terminal = %+v, stop %q", b.Terminal, b.StopID)
	}
}

// turnEnded is what the lead's stop hook writes, then the pass.
func (p *transcriptPane) turnEnded() {
	p.t.Helper()
	p.set("state", "needs_you")
	p.set("reason", "stop")
	p.set(sessionhost.OptStopID, "fedcba9876543210")
	if err := p.s.Host.Sync(p.t.Context()); err != nil {
		p.t.Fatal(err)
	}
	p.s.settleGonePrompts()
}

// restart drops what Admiral holds in memory of the panes.
func (p *transcriptPane) restart() { p.s.terminalStops.Clear() }

func (p *transcriptPane) clock() *time.Time {
	now := time.UnixMilli(10_000_000)
	p.s.promptNow = func() time.Time { return now }
	return &now
}

func TestAQuestionNoHookReportedIsRaisedOnceItsGraceHasPassed(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	question := conversation.Prompts{Known: true, Question: now.UnixMilli()}
	p.passOver("working", "", 0, question)
	if s, _, _ := p.standing(); s != "working" {
		t.Errorf("state = %q before a hook could have said so, want working", s)
	}
	*now = now.Add(promptLineLag)
	p.s.settleGonePrompts()
	if s, r, id := p.standing(); s != "needs_you" || r != "question" || id == "" {
		t.Fatalf("%s %q stop %q, want a question stop", s, r, id)
	}
	for name, after := range map[string]conversation.Prompts{
		"answered": {Known: true, Answered: now.UnixMilli()},
		"canceled": {Known: true, Question: question.Question, Aborted: now.UnixMilli()},
	} {
		p.passOver("working", "", 0, after)
		if s, _, _ := p.standing(); s != "working" {
			t.Errorf("%s: state = %q, want it left working", name, s)
		}
	}
}

func TestAnAnswerTheHookReportedStandsBeforeTheTranscriptShowsIt(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	asked := now.Add(-time.Minute).UnixMilli()
	p.passOver("working", "", 0, conversation.Prompts{Known: true})
	p.set("answered-at", strconv.FormatInt(now.UnixMilli(), 10))
	p.open = conversation.Prompts{Known: true, Question: asked}
	p.s.settleGonePrompts()
	if s, _, _ := p.standing(); s != "working" {
		t.Errorf("state = %q, want the answered question left alone", s)
	}
}

func TestOnlyALastingReadFailureSaysCopilotMayBeWaiting(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	p.passOver("working", "", 0, conversation.Prompts{})
	*now = now.Add(unreadFor - time.Millisecond)
	p.s.settleGonePrompts()
	p.open = conversation.Prompts{Known: true}
	p.s.settleGonePrompts()
	p.open = conversation.Prompts{}
	p.s.settleGonePrompts()
	*now = now.Add(time.Millisecond)
	p.s.settleGonePrompts()
	if s, _, _ := p.standing(); s != "working" {
		t.Fatalf("state = %q after short failures, want working", s)
	}
	*now = now.Add(unreadFor)
	p.s.settleGonePrompts()
	s, r, id := p.standing()
	if s != "needs_you" || r != terminalWaitReason || id == "" {
		t.Fatalf("%s %q stop %q, want a terminal wait", s, r, id)
	}
	if got := p.listed().Terminal; got == nil || !got.Uncertain || got.Permission {
		t.Errorf("terminal = %+v, want an uncertain one", got)
	}
	p.restart()
	p.beside()
	p.wantWaiting(terminalWaitReason, id)
	p.open = conversation.Prompts{Known: true}
	p.s.settleGonePrompts()
	if s, _, _ := p.standing(); s != "working" {
		t.Errorf("state = %q once it could be read, want working", s)
	}
}

func TestAPromptKeepsItsStopWhileItsTranscriptCanNotBeRead(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	p.passOver("needs_you", permReason, 1000, asked("r1"))
	p.open = conversation.Prompts{}
	p.s.settleGonePrompts()
	*now = now.Add(unreadFor)
	p.beside()
	p.wantWaiting(permReason, hookStop)
	if got := p.listed().Terminal; got == nil || !got.Uncertain || !slices.Equal(got.Asks, []string{askedCommand}) {
		t.Errorf("terminal = %+v, want the command seen and uncertain", got)
	}
	p.open = asked("r1")
	p.s.settleGonePrompts()
	p.wantWaiting(permReason, hookStop)

	// A hook's later stamp is another prompt behind the first.
	p.open = conversation.Prompts{}
	p.set(sessionhost.OptRaised, strconv.FormatInt(now.UnixMilli(), 10))
	p.s.settleGonePrompts()
	if _, _, id := p.standing(); id == hookStop || id == "" {
		t.Errorf("stop %q after a second prompt's hook, want a new one", id)
	}
}

func TestAnElicitationDialogWaitsUntilTheLeadGoesOn(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	quiet := conversation.Prompts{Known: true, Ended: 2000, Moved: 500}
	p.passOver("needs_you", elicitationReason, 1000, quiet)
	p.wantWaiting(elicitationReason, hookStop)
	if got := p.listed().Terminal; got == nil || got.Permission {
		t.Errorf("terminal = %+v, want a wait of unknown kind", got)
	}
	p.beside()
	p.wantWaiting(elicitationReason, hookStop)
	p.open = conversation.Prompts{Known: true, Ended: 2000, Moved: 3500}
	p.set("state", "working")
	p.set("reason", "")
	if err := p.s.Host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.s.settleGonePrompts()
	if s, _, _ := p.standing(); s != "working" {
		t.Errorf("state = %q once the lead went on, want working", s)
	}
}

func TestInterruptPressesEscOnlyOverCopilotsMessageBox(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	box, err := os.ReadFile("../keymap/testdata/copilot/box-working-empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.holdSent("")
	p.set("state", "working")
	p.set("reason", "")
	if err := p.s.Host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.open = conversation.Prompts{Known: true}
	if code, body := p.interrupt(); code != http.StatusConflict {
		t.Errorf("no box = %d %s, want 409", code, body)
	}
	p.screen = string(box)
	p.open = conversation.Prompts{}
	if code, body := p.interrupt(); code != http.StatusOK {
		t.Fatalf("a box over an unreadable transcript = %d %s, want 200", code, body)
	}
	if got := p.sentWith("\x1b"); got != "\x1b" {
		t.Errorf("the pane read %q, want one Esc", got)
	}
}

func TestAPaneRemembersTheTerminalPromptAnnounced(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, asked("r1"))
	if p.s.Announced("alpha", "", hookStop) {
		t.Error("announced before it was")
	}
	// A hook that says working blanks the pane's stop id until the next pass.
	p.set(sessionhost.OptStopID, "")
	p.s.Announce("alpha", "", hookStop)
	p.s.Announce("alpha", "", "fedcba9876543210")
	p.restart()
	if !p.s.Announced("alpha", "", hookStop) || p.s.Announced("alpha", "", "fedcba9876543210") {
		t.Error("want only the announced prompt remembered")
	}
}

func TestAMissingTranscriptSaysCopilotMayBeWaitingOnceTheShipHasHadATurn(t *testing.T) {
	t.Parallel()
	for _, turned := range []struct{ state, reason string }{{"working", ""}, {"needs_you", "stop"}} {
		p := newTranscriptPane(t)
		now := p.clock()
		// However long the ship sat before its first turn, the grace starts with the turn.
		for _, idle := range []struct{ state, reason string }{{"", ""}, {"needs_you", "not_started"}} {
			p.passOver(idle.state, idle.reason, 0, conversation.Prompts{Absent: true})
			*now = now.Add(unreadFor)
			p.s.settleGonePrompts()
			if s, r, _ := p.standing(); s != idle.state || r != idle.reason {
				t.Errorf("%s %q before a turn, want %s %q kept", s, r, idle.state, idle.reason)
			}
		}
		p.passOver(turned.state, turned.reason, 0, conversation.Prompts{Absent: true})
		if s, r, _ := p.standing(); s != turned.state || r != turned.reason {
			t.Errorf("%s %q on the turn's first read, want no warning yet", s, r)
		}
		*now = now.Add(unreadFor)
		p.s.settleGonePrompts()
		if s, r, _ := p.standing(); s != "needs_you" || r != terminalWaitReason {
			t.Errorf("after %s: %s %q, want a terminal wait", turned.state, s, r)
		}
	}
}

// hookRaises writes what the notification hook writes for a prompt.
func (p *transcriptPane) hookRaises(stop string, raised int64) {
	p.set("state", "needs_you")
	p.set("reason", permReason)
	p.set(sessionhost.OptStopID, stop)
	p.set(sessionhost.OptRaised, strconv.FormatInt(raised, 10))
}

func TestAHooksLaterWriteForTheSamePromptIsNotListedAsAnother(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("working", "", 0, asked("r1"))
	first := p.listed().StopID
	p.hookRaises("fedcba9876543210", 2000)
	if got := p.listed().StopID; first == "" || got != first {
		t.Errorf("listed %q after the hook, want %q kept", got, first)
	}
	p.s.settleGonePrompts()
	if got := p.listed().StopID; got != first {
		t.Errorf("listed %q after the pass, want %q kept", got, first)
	}
}

func TestAPromptBehindAnUnreadOneTakesTheHooksStop(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", permReason, 1000, asked("r1"))
	p.open = conversation.Prompts{}
	p.s.settleGonePrompts()
	const second = "fedcba9876543210"
	p.hookRaises(second, 2000)
	p.s.settleGonePrompts()
	p.s.settleGonePrompts()
	if got := p.listed().StopID; got != second {
		t.Errorf("listed %q, want the hook's own %q", got, second)
	}
}

func TestARestartListsTheStopThePaneRemembers(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("working", "", 0, asked("r1"))
	first := p.listed().StopID
	p.restart()
	p.hookRaises("fedcba9876543210", 2000)
	if got := p.listed().StopID; got != first {
		t.Errorf("listed %q before the first pass, want %q", got, first)
	}
}

func TestAnIdleCopilotBoatMayBeWaitingAndGoesBackToIdle(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	p.boat("idle", "")
	was := p.listed().Crew[0]
	p.open = conversation.Prompts{Absent: true}
	p.s.settleGonePrompts()
	*now = now.Add(unreadFor)
	p.s.settleGonePrompts()
	if b := p.listed().Crew[0]; b.Terminal == nil || !b.Terminal.Uncertain || b.StopID == "" {
		t.Fatalf("boat = %+v, want an uncertain terminal wait", b)
	}
	p.open = conversation.Prompts{Known: true}
	p.s.settleGonePrompts()
	if b := p.listed().Crew[0]; b.Terminal != nil || b.Status != was.Status || b.Reason != was.Reason {
		t.Errorf("boat = %+v, want it %s again", b, was.Status)
	}
}

func TestATurnThatEndedAsTheTranscriptCameBackStaysEnded(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	p.passOver("working", "", 0, conversation.Prompts{})
	*now = now.Add(unreadFor)
	p.s.settleGonePrompts()
	p.wantWaiting(terminalWaitReason, p.stopID())
	p.open = conversation.Prompts{Known: true, Moved: now.UnixMilli() + 1}
	p.turnEnded()
	if s, r, id := p.standing(); s != "needs_you" || r != "stop" || id != "fedcba9876543210" {
		t.Errorf("%s %q stop %q, want the turn's own stop", s, r, id)
	}
	if got := p.listed().Terminal; got != nil {
		t.Errorf("terminal = %+v, want none", got)
	}
}

func TestAPermissionRefusedWhileItsTranscriptCouldNotBeReadEndsOnItsAbort(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		aborted   int64
		want, why string
	}{{1006, "needs_you", "stop"}, {0, "needs_you", permReason}} {
		p := newTranscriptPane(t)
		p.passOver("needs_you", permReason, 1000, asked("r1"))
		p.open = conversation.Prompts{}
		p.s.settleGonePrompts()
		p.open = conversation.Prompts{Known: true, Refused: true, Ended: 1005, Aborted: c.aborted}
		p.s.settleGonePrompts()
		if s, r, _ := p.standing(); s != c.want || r != c.why {
			t.Errorf("aborted at %d: %s %q, want %s %q", c.aborted, s, r, c.want, c.why)
		}
	}
}

func TestAPromptThatOnlyMayHaveBeenWaitingGetsANewStopOnceItIsSeen(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := p.clock()
	p.passOver("working", "", 0, conversation.Prompts{})
	*now = now.Add(unreadFor)
	p.s.settleGonePrompts()
	maybe := p.listed().StopID
	p.open = asked("r1")
	p.s.settleGonePrompts()
	seen := p.listed().StopID
	if seen == "" || seen == maybe {
		t.Errorf("stop %q after %q, want a new one", seen, maybe)
	}
	p.s.settleGonePrompts()
	if got := p.listed().StopID; got != seen {
		t.Errorf("stop %q on the next pass, want %q still", got, seen)
	}
}

// lose runs one pass whose write the host commits and whose reply never arrives.
func (p *transcriptPane) lose() {
	host := p.s.Host
	p.s.Host = gatedHost{host, func(written bool) bool { return written }}
	defer func() { p.s.Host = host }()
	p.pass()
}

func TestACrewApprovalWithTheSameTextIsToldOfWhenItsWritesReplyIsLost(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.boat("needs_you", permReason)
	p.s.TranscriptPrompts = func(_, crew string) (conversation.Prompts, bool) { return p.open, crew == "mate" }
	p.open = asked("r1")
	p.pass()
	before := p.listed().Crew[0]
	p.open = asked("r2")
	p.lose()
	var told []string
	p.s.OnChange = func() { told = append(told, p.listed().Crew[0].StopID) }
	p.pass()
	after := p.listed().Crew[0]
	if !reflect.DeepEqual(before.Terminal, after.Terminal) || before.StopID == after.StopID {
		t.Fatalf("want the same words under a new stop: %+v %q, then %+v %q", before.Terminal, before.StopID, after.Terminal, after.StopID)
	}
	if !slices.Contains(told, after.StopID) {
		t.Errorf("told of stops %q, want %q among them", told, after.StopID)
	}
}

func TestAnApprovalIsUnseenWhenItsWritesReplyIsLost(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	p.passOver("needs_you", "question", 1000, conversation.Prompts{Known: true, Question: 995})
	p.s.track("alpha")
	p.s.mu.Lock()
	p.s.tracks["alpha"].Since = time.Unix(1, 0)
	p.s.mu.Unlock()
	if sh, err := p.s.MarkSeen("alpha", p.listed().StopSince); err != nil || !sh.Seen {
		t.Fatalf("the question was not marked seen: %v", err)
	}
	p.open = asked("r1")
	p.open.Question = 995
	p.lose()
	p.pass()
	if sh := p.listed(); sh.Reason != permReason || sh.Seen {
		t.Errorf("%q seen %v, want the approval unseen", sh.Reason, sh.Seen)
	}
	if _, err := p.s.MarkSeen("alpha", p.listed().StopSince); err != nil {
		t.Fatal(err)
	}
	p.pass()
	if !p.listed().Seen {
		t.Error("a later pass forgot that the approval was seen")
	}
}
