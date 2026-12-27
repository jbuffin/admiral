package ships

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// transcriptPane is a Copilot ship without a server, whose transcript says what the test puts in open.
type transcriptPane struct {
	*answerPane
	open   conversation.Prompts
	screen string // what a capture of any pane gives
}

type paintedHost struct {
	sessionhost.SessionHost
	screen *string
}

func (h paintedHost) Capture(context.Context, sessionhost.PaneID) (string, error) {
	return *h.screen, nil
}

const askedCommand = "touch a.txt && sleep 150"

func permissionScreen(command string) string {
	return "╭──────╮\n│ Do you want to run this command? │\n│ ╭──╮ │\n│ │ " + command + " │ │\n│ ╰──╯ │\n│ ❯ 1. Yes │\n│ ↑/↓ to navigate · enter to select · esc to cancel │\n╰──────╯\n"
}

func questionScreen(text string, labels ...string) string {
	return " Copilot needs information.\n " + text + "\n\n ❯ " + strings.Join(labels, "\n   ") + "\n   Other (type your answer)\n\n ↑/↓ select · enter accept · ctrl+d decline · esc cancel\n────\n"
}

func newTranscriptPane(t *testing.T) *transcriptPane {
	t.Helper()
	p := &transcriptPane{answerPane: newLaunchedPane(t, "copilot", nil, false, func(stdin string) string { return "stty raw -echo; exec cat > " + stdin })}
	p.s.TranscriptPrompts = func(string, string) (conversation.Prompts, bool) { return p.open, true }
	p.screen = permissionScreen(askedCommand)
	p.s.Host = paintedHost{p.s.Host, &p.screen}
	p.needsYou(permReason)
	return p
}

func asked(requests ...string) conversation.Prompts {
	p := conversation.Prompts{Known: true}
	for _, r := range requests {
		p.Open = append(p.Open, conversation.Prompt{Request: r, Item: "item-" + r, Ask: askedCommand})
	}
	return p
}

func (p *transcriptPane) allow(item string) (int, string) {
	return p.post(`{"card":"permission","reason":"` + permReason + `","choice":"allow","item":"` + item + `"}`)
}

func TestAdmiralAnswersNoPromptOfACopilotShipWithoutAServer(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	for name, open := range map[string]conversation.Prompts{
		"one open": asked("req-1"), "two open": asked("req-1", "req-2"), "unreadable": {}, "none read yet": {Known: true},
	} {
		p.open = open
		for card, body := range map[string]string{
			"permission": `{"card":"permission","reason":"` + permReason + `","choice":"allow","item":"item-req-1"}`,
			"question":   `{"card":"question","reason":"question","item":"q1","option":1,"stop_id":"` + p.stopID() + `"}`,
		} {
			if code, got := p.post(body); code != http.StatusConflict || !strings.Contains(got, `"code":"answer_in_terminal"`) {
				t.Errorf("%s, %s card: %d %s, want 409 answer_in_terminal", name, card, code, got)
			}
		}
		for _, a := range []StopAnswer{{Reason: permReason, Choice: "allow"}, {Reason: permReason, Choice: "deny"}} {
			a.StopID = p.stopID()
			var refused *StopRefused
			if err := p.s.AnswerStop(context.Background(), "alpha", a); !errors.As(err, &refused) || !strings.Contains(err.Error(), "terminal") {
				t.Errorf("%s: AnswerStop = %v, want it sent to the terminal", name, err)
			}
		}
	}
	if got := p.option(sessionhost.OptStopAnswered); got != "" {
		t.Errorf("stop marked answered %q by a refused answer", got)
	}
	p.needsYou("question")
	var refused *StopRefused
	if err := p.s.AnswerStop(context.Background(), "alpha", StopAnswer{StopID: p.stopID(), Reason: "question", Text: "blue"}); !errors.As(err, &refused) {
		t.Errorf("AnswerStop with text at a question = %v, want it refused", err)
	}
	p.holdSent("")
}

func TestAdmiralAnswersNoPromptOfACopilotBoatWithoutAServer(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	stdin := p.boat("needs_you", permReason)
	p.open = asked("req-1")

	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/crew/mate/answer",
		strings.NewReader(`{"card":"permission","reason":"`+permReason+`","choice":"allow","item":"item-req-1"}`)))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"answer_in_terminal"`) {
		t.Errorf("answer = %d %s, want 409 answer_in_terminal", rec.Code, rec.Body)
	}
	holdsFor(t, time.Second, "the boat read keys", func() bool { b, _ := os.ReadFile(stdin); return len(b) == 0 })
}

// boat adds a Copilot crew boat without a server, and gives the file its pane's input goes to.
func (p *transcriptPane) boat(state, reason string) (stdin string) {
	p.t.Helper()
	stdin = filepath.Join(p.t.TempDir(), "boat-stdin")
	for _, args := range [][]string{
		{"new-window", "-d", "-t", "=alpha:", "-n", "mate", "stty raw -echo; exec cat > " + stdin},
		{"set-option", "-w", "-t", "=alpha:mate", "@admiral-crew-name", "mate"},
		{"set-option", "-w", "-t", "=alpha:mate", "@admiral-harness", "copilot"},
		{"set-option", "-p", "-t", "=alpha:mate", "@admiral-state", state},
		{"set-option", "-p", "-t", "=alpha:mate", "@admiral-reason", reason},
	} {
		if out, err := exec.Command(p.tmux, append([]string{"-S", p.sock}, args...)...).CombinedOutput(); err != nil {
			p.t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
	return stdin
}

// Over a real reader of a recorded session.
func TestASecondCopilotPromptStillNeedsTheEngineerOnceTheFirstCompletes(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	recorded, err := os.ReadFile("../conversation/testdata/copilot-two-prompts.events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	lines := strings.SplitAfter(string(recorded), "\n")
	// writeThrough writes the recording up to the nth line of a kind.
	writeThrough := func(kind string, n int) {
		for len(lines) > 0 && n > 0 {
			if strings.HasPrefix(lines[0], `{"type":"`+kind+`"`) {
				n--
			}
			if _, err := f.WriteString(lines[0]); err != nil {
				t.Fatal(err)
			}
			lines = lines[1:]
		}
	}
	var mu sync.Mutex
	reader := conversation.NewWholeReader(conversation.Options{Harness: "copilot"})
	prompts := func() conversation.Prompts {
		mu.Lock()
		defer mu.Unlock()
		got, err := reader.Prompts(f)
		if err != nil {
			t.Error(err)
		}
		return got
	}
	p.s.TranscriptPrompts = func(string, string) (conversation.Prompts, bool) { return prompts(), true }

	writeThrough("permission.requested", 2)
	if both := prompts(); len(both.Open) != 2 {
		t.Fatalf("open = %+v, want two", both.Open)
	}
	p.needsYou(permReason)
	p.s.settleGonePrompts()
	first := p.stopID()

	writeThrough("permission.completed", 1)
	p.working()
	p.s.settleGonePrompts()

	if state, reason := p.option("state"), p.reason(); state != "needs_you" || reason != permReason {
		t.Fatalf("pane = %s %s, want the second prompt still needing the engineer", state, reason)
	}
	if next := p.stopID(); next == first {
		t.Errorf("stop id = %s for both prompts, want the second to notify of its own", next)
	}
}

func TestAGoneCopilotPromptClearsABoatsNeedsYou(t *testing.T) {
	t.Parallel()
	p := newTranscriptPane(t)
	for _, args := range [][]string{
		{"new-window", "-d", "-t", "=alpha:", "-n", "mate", "exec cat >/dev/null"},
		{"set-option", "-w", "-t", "=alpha:mate", "@admiral-crew-name", "mate"},
		{"set-option", "-w", "-t", "=alpha:mate", "@admiral-harness", "copilot"},
		{"set-option", "-p", "-t", "=alpha:mate", "@admiral-state", "needs_you"},
		{"set-option", "-p", "-t", "=alpha:mate", "@admiral-reason", permReason},
		{"set-option", "-p", "-t", "=alpha:mate", "@admiral-raised-at", "1000"},
	} {
		if out, err := exec.Command(p.tmux, append([]string{"-S", p.sock}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	if err := p.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.open = conversation.Prompts{Known: true, Ended: 1001, Refused: true, Aborted: 1002}

	p.s.settleGonePrompts()

	out, err := exec.Command(p.tmux, "-S", p.sock, "show-options", "-p", "-v", "-t", "=alpha:mate", "@admiral-reason").Output()
	if err != nil || strings.TrimSpace(string(out)) != "stop" {
		t.Errorf("boat's reason = %q (%v), want stop", out, err)
	}
}
