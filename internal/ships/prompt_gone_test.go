package ships

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// set writes a pane option of the ship's, "" to unset it.
func (p *answerPane) set(name, value string) {
	p.t.Helper()
	args := []string{"-S", p.sock, "set-option", "-p", "-t", p.pane, "@admiral-" + name, value}
	if value == "" {
		args = []string{"-S", p.sock, "set-option", "-p", "-u", "-q", "-t", p.pane, "@admiral-" + name}
	}
	if out, err := exec.Command(p.tmux, args...).CombinedOutput(); err != nil {
		p.t.Fatalf("set %s: %v: %s", name, err, out)
	}
}

// passOver leaves the pane as a hook does for a prompt raised at the given millisecond, then runs the pass.
func (p *transcriptPane) passOver(state, reason string, raised int64, prompts conversation.Prompts) (string, string) {
	p.t.Helper()
	stamp := ""
	if raised != 0 {
		stamp = strconv.FormatInt(raised, 10)
	}
	p.set("state", state)
	p.set("reason", reason)
	p.set("waiting", "")
	p.set("answered-at", "")
	p.s.terminalStops.Clear()
	p.set(sessionhost.OptRaised, stamp)
	p.set(sessionhost.OptStopID, "0123456789abcdef")
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
	p.open = prompts
	p.s.settleGonePrompts()
	return p.option("state"), p.option("reason")
}

func TestAGoneCopilotPromptClearsTheNeedsYouItRaised(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	const raised = 1000
	gone := func(edit func(*conversation.Prompts)) conversation.Prompts {
		g := conversation.Prompts{Known: true, Ended: raised + 5}
		edit(&g)
		return g
	}
	refused := func(g *conversation.Prompts) { g.Refused = true }
	aborted := func(g *conversation.Prompts) { g.Refused, g.Aborted = true, raised+6 }
	for name, c := range map[string]struct {
		state, reason string
		raised        int64
		prompts       conversation.Prompts
		want, why     string
	}{
		"refused, then aborted":             {"needs_you", permReason, raised, gone(aborted), "needs_you", "stop"},
		"approved":                          {"needs_you", permReason, raised, gone(func(*conversation.Prompts) {}), "working", ""},
		"refused and Copilot goes on":       {"needs_you", permReason, raised, gone(func(g *conversation.Prompts) { g.Refused, g.Went = true, true }), "working", ""},
		"refused and nothing more yet":      {"needs_you", permReason, raised, gone(refused), "needs_you", permReason},
		"aborted after a key wrote working": {"working", "", raised, gone(aborted), "needs_you", "stop"},
		// The hook can run before the request's line, and an earlier prompt's end is not this one's.
		"raised after the last one ended": {"needs_you", permReason, raised + 10, gone(aborted), "needs_you", permReason},
		"no hook said when":               {"needs_you", permReason, 0, gone(aborted), "needs_you", permReason},
		"one still open":                  {"needs_you", permReason, raised, gone(func(g *conversation.Prompts) { g.Open = asked("r").Open }), "needs_you", permReason},
		"the prompts can't be read":       {"needs_you", permReason, raised, gone(func(g *conversation.Prompts) { aborted(g); g.Known = false }), "needs_you", permReason},
		"a newer stop":                    {"needs_you", "stop", raised, gone(func(*conversation.Prompts) {}), "needs_you", "stop"},
		"a bell":                          {"needs_you", "bell", raised, gone(aborted), "needs_you", "bell"},
	} {
		if state, reason := p.passOver(c.state, c.reason, c.raised, c.prompts); state != c.want || reason != c.why {
			t.Errorf("%s: %s %q, want %s %q", name, state, reason, c.want, c.why)
		}
		if name == "refused, then aborted" {
			if id := p.stopID(); id == "0123456789abcdef" {
				t.Error("the new stop kept the prompt's stop id")
			}
			if left := p.option(sessionhost.OptRaised); left != "" {
				t.Errorf("raised-at = %q after the prompt was settled, want it gone", left)
			}
		}
	}
}

func TestARecordedCopilotNoOrEscClearsTheShipsNeedsYou(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	for name, want := range map[string]string{
		"copilot-no-one-of-two":          "needs_you stop",
		"copilot-esc-two":                "needs_you stop",
		"copilot-esc-one":                "needs_you stop",
		"copilot-esc-subagent-and-main":  "needs_you stop",
		"copilot-no-background-subagent": "working ",
	} {
		f, err := os.Open("../conversation/testdata/" + name + ".events.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		got, err := conversation.NewWholeReader(conversation.Options{Harness: "copilot"}).Prompts(f)
		if err != nil {
			t.Fatal(err)
		}
		// Every recording's hooks ran within a second before its end.
		state, reason := p.passOver("needs_you", permReason, got.Ended-int64(time.Second/time.Millisecond), got)
		if state+" "+reason != want {
			t.Errorf("%s: %s %q, want %q", name, state, reason, want)
		}
	}
}

func TestACopilotQuestionLeftBehindAPromptNeedsTheEngineer(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	const raised = 1000
	// The question's own stamp is taken from the clock, so what answers it is far ahead of that.
	later := time.Now().Add(time.Hour).UnixMilli()
	waiting := conversation.Prompts{Known: true, Ended: raised + 5, Question: raised - 5}
	for name, c := range map[string]struct {
		state, reason string
		prompts       conversation.Prompts
		want, why     string
	}{
		"allowed":                    {"working", "", waiting, "needs_you", "question"},
		"reason still the prompt's":  {"needs_you", permReason, waiting, "needs_you", "question"},
		"still being asked":          {"needs_you", "question", waiting, "needs_you", "question"},
		"a hook wrote over it":       {"working", "", conversation.Prompts{Known: true, Question: raised - 5}, "needs_you", "question"},
		"Esc on the question":        {"needs_you", "question", conversation.Prompts{Known: true, Aborted: later}, "needs_you", "stop"},
		"answered with no hook told": {"needs_you", "question", conversation.Prompts{Known: true, Answered: later}, "working", ""},
		"an older answer":            {"needs_you", "question", conversation.Prompts{Known: true, Ended: raised + 5, Answered: raised - 5}, "needs_you", "question"},
	} {
		if state, reason := p.passOver(c.state, c.reason, raised, c.prompts); state != c.want || reason != c.why {
			t.Errorf("%s: %s %q, want %s %q", name, state, reason, c.want, c.why)
		}
	}
}

func (p *transcriptPane) pass() (string, string) {
	p.t.Helper()
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
	p.s.settleGonePrompts()
	return p.option("state"), p.option("reason")
}

// hookWorking is a hook writing working over whatever the pane says.
func (p *transcriptPane) hookWorking() {
	p.set("state", "working")
	p.set("reason", "")
	p.set(sessionhost.OptStopID, "")
}

func TestAHooksLateWorkingDoesNotHideAWaitingCopilotQuestion(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	const raised = 1000
	waiting := conversation.Prompts{Known: true, Ended: raised + 5, Question: raised - 5}
	p.passOver("working", "", raised, waiting)
	first := p.stopID()
	p.hookWorking()
	if state, reason := p.pass(); state != "needs_you" || reason != "question" {
		t.Fatalf("%s %q after a late hook, want needs_you question", state, reason)
	}
	if again := p.stopID(); again != first {
		t.Errorf("stop id = %s, want %s again, so it does not notify twice", again, first)
	}
}

func TestARecordedCopilotQuestionBehindAPromptCanBeAnswered(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	recording, err := os.ReadFile("../conversation/testdata/copilot-question-behind-prompt.events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	read := func(through string) conversation.Prompts {
		t.Helper()
		path := filepath.Join(t.TempDir(), "events.jsonl")
		at := bytes.Index(recording, []byte(through))
		end := at + bytes.IndexByte(recording[at:], '\n') + 1
		if err := os.WriteFile(path, recording[:end], 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		got, err := conversation.NewWholeReader(conversation.Options{Harness: "copilot"}).Prompts(f)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	allowed := read(`"type":"permission.completed"`)
	if state, reason := p.passOver("working", "", allowed.Ended-1000, allowed); state != "needs_you" || reason != "question" {
		t.Errorf("once allowed: %s %q, want needs_you question", state, reason)
	}
}

func TestARewoundCopilotTranscriptStopsAShipStillNeedingYou(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	data, err := os.ReadFile("../conversation/testdata/copilot-before-undo.events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	const at = "2026-12-27T17:02:33.671Z"
	rewind := `{"type":"session.info","data":{"infoType":"rewind"},"id":"6caffa35-2fa8-47e9-8d46-82e53b717464","timestamp":"` + at + `"}`
	when, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := conversation.NewWholeReader(conversation.Options{Harness: "copilot"})
	read := func(lines []string) conversation.Prompts {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		got, err := r.Prompts(f)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	read(lines)
	rewound := read(append(lines[:6:6], rewind))
	before, after := when.UnixMilli()-1000, when.UnixMilli()+1000
	for name, c := range map[string]struct {
		reason    string
		raised    int64
		want, why string
	}{
		"a permission from before the undo": {permReason, before, "needs_you", "stop"},
		"a question from before the undo":   {"question", before, "needs_you", "stop"},
		"a permission raised after it":      {permReason, after, "needs_you", permReason},
	} {
		if state, reason := p.passOver("needs_you", c.reason, c.raised, rewound); state != c.want || reason != c.why {
			t.Errorf("%s: %s %q, want %s %q", name, state, reason, c.want, c.why)
		}
	}
}

// hookFirst lets a hook's write land just before the next write to the pane.
type hookFirst struct {
	sessionhost.SessionHost
	hook func()
}

func (h *hookFirst) fire() {
	if hook := h.hook; hook != nil {
		h.hook = nil
		hook()
	}
}

func (h *hookFirst) SetOptions(ctx context.Context, t sessionhost.Target, opts []sessionhost.Option) error {
	h.fire()
	return h.SessionHost.SetOptions(ctx, t, opts)
}

func (h *hookFirst) SetPaneOptionsIf(ctx context.Context, pane sessionhost.PaneID, held map[string]string, opts []sessionhost.Option) (bool, error) {
	h.fire()
	return h.SessionHost.SetPaneOptionsIf(ctx, pane, held, opts)
}

func TestAHookThatLandsWhileAGonePromptIsSettledWins(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	host := &hookFirst{SessionHost: p.s.Host}
	p.s.Host = host
	const raised = 1000
	host.hook = func() {
		p.set("state", "needs_you")
		p.set("reason", permReason)
		p.set(sessionhost.OptStopID, "fedcba9876543210")
		p.set(sessionhost.OptRaised, "2000")
	}
	state, reason := p.passOver("needs_you", permReason, raised, conversation.Prompts{Known: true, Ended: raised + 5})
	if state != "needs_you" || reason != permReason || p.stopID() != "fedcba9876543210" || p.option(sessionhost.OptRaised) != "2000" {
		t.Errorf("%s %q, stop %s, raised %s; want the hook's prompt", state, reason, p.stopID(), p.option(sessionhost.OptRaised))
	}
}

func TestAPromptRaisedMomentsAgoWaitsForItsRequestLine(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	now := time.UnixMilli(10_000_000)
	p.s.promptNow = func() time.Time { return now }
	// An earlier prompt's end, stamped by a clock a little ahead of the hook's.
	raised := now.UnixMilli() - 500
	earlier := conversation.Prompts{Known: true, Ended: raised}
	if state, _ := p.passOver("needs_you", permReason, raised, earlier); state != "needs_you" {
		t.Errorf("state = %s before the request's line can be there, want needs_you", state)
	}
	now = now.Add(promptLineLag)
	p.s.settleGonePrompts()
	if state := p.option("state"); state != "working" {
		t.Errorf("state = %s once the line would show, want working", state)
	}
}
