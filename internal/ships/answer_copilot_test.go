package ships

// Answering a Copilot pane's permission or question from the card sends Copilot's keys, replayed on a real tmux pane.

import (
	"context"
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
	"github.com/jbuffin/admiral/internal/state"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

type answerPane struct {
	t     *testing.T
	s     *Service
	mux   *http.ServeMux
	tmux  string
	sock  string
	stdin string
	pane  string
}

// newAnswerPane runs ship "alpha" of the given harness in a raw-mode pane that records every byte it is sent.
func newAnswerPane(t *testing.T, harness string, questions []conversation.Item) *answerPane {
	t.Helper()
	return newPaneRunning(t, harness, questions, func(stdin string) string { return "stty raw -echo; exec cat > " + stdin })
}

// newPaneRunning is newAnswerPane with the pane's own command, given the file it should log its keys to.
func newPaneRunning(t *testing.T, harness string, questions []conversation.Item, command func(stdin string) string) *answerPane {
	t.Helper()
	// A Copilot pane here was launched as a server; only a server's prompt takes an answer.
	return newLaunchedPane(t, harness, questions, harness == "copilot", command)
}

func newLaunchedPane(t *testing.T, harness string, questions []conversation.Item, served bool, command func(stdin string) string) *answerPane {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "sa")
	sock := filepath.Join(dir, "tmux.sock")
	h := newTestHost(tmux, sock)
	ctx := tmuxtest.Go(t, h.Run)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	stdin := filepath.Join(dir, "stdin")
	launch := []string{"new-session", "-d", "-s", "alpha", command(stdin)}
	if served {
		launch = append(launch[:4], "sh", "-c", command(stdin), "sh", "--ui-server")
	}
	for _, args := range [][]string{
		launch,
		{"set-option", "-t", "alpha", "@admiral-name", "alpha"},
		{"set-option", "-t", "alpha", "@admiral-harness", harness},
	} {
		if out, err := exec.Command(tmux, append([]string{"-S", sock}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	if err := h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	pane, err := exec.Command(tmux, "-S", sock, "list-panes", "-t", "alpha", "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() }) // its settle timer must not write after the test
	s := &Service{Host: h, State: st, Hub: server.NewHub(), RiskAccepted: acceptAll,
		Launcher:  &launcher.Launcher{Home: dir, Tmux: tmux, Socket: sock, Ops: sessionhost.OpenAt(tmux, sock), Config: func() *config.Config { return &config.Config{} }},
		Questions: func(string, string) []conversation.Item { return questions }}
	mux := http.NewServeMux()
	s.Routes(mux)
	time.Sleep(500 * time.Millisecond) // the pane must be reading before keys arrive
	return &answerPane{t: t, s: s, mux: mux, tmux: tmux, sock: sock, stdin: stdin, pane: strings.TrimSpace(string(pane))}
}

// hostPane is the pane as the host names it; p.pane is tmux's own id, for the calls that go to tmux directly.
func (p *answerPane) hostPane() string {
	p.t.Helper()
	id, err := sessionhost.PaneAt(p.sock, p.pane)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(id)
}

func (p *answerPane) needsYou(reason string) {
	p.t.Helper()
	if err := p.s.setPaneState(context.Background(), p.hostPane(), "needs_you", reason); err != nil {
		p.t.Fatal(err)
	}
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
}

func (p *answerPane) reason() string {
	p.t.Helper()
	out, err := exec.Command(p.tmux, "-S", p.sock, "show-options", "-p", "-v", "-t", p.pane, "@admiral-reason").Output()
	if err != nil {
		p.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func (p *answerPane) post(body string) (int, string) {
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/answer", strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

// sent is what the pane has read so far, waiting for want when it is not empty.
func (p *answerPane) sent(want string) string {
	p.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, _ := os.ReadFile(p.stdin)
		if want == "" {
			time.Sleep(300 * time.Millisecond)
			b, _ = os.ReadFile(p.stdin)
			return string(b)
		}
		if string(b) == want || time.Now().After(deadline) {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func askItem(id string, pending bool, labels ...string) conversation.Item {
	q := &conversation.Question{Text: "Which one?", Pending: pending}
	for _, l := range labels {
		q.Options = append(q.Options, conversation.Option{Label: l})
	}
	return conversation.Item{ID: id, Kind: "question", Question: q}
}

const downEnter = "\x1b[B\r"

// A Claude or Codex pane gets no card for a Copilot notification reason.
func checkNotificationReasonsAreCopilotsAlone(t *testing.T) {
	t.Helper()
	for _, harness := range []string{"claude", "codex"} {
		p := newAnswerPane(t, harness, []conversation.Item{askItem("q", true, "Red")})
		p.needsYou("notification:permission_prompt")
		code, msg := p.post(`{"card":"permission","reason":"notification:permission_prompt","choice":"allow"}`)
		if code != http.StatusConflict {
			t.Errorf("a %s pane on notification:permission_prompt = %d %s, want 409", harness, code, msg)
		}
		if got := p.sent(""); got != "" {
			t.Errorf("a %s pane was sent %q, want nothing", harness, got)
		}
	}
}

func TestCopilotPermissionAllowSendsYesAndDenySendsEscThenStops(t *testing.T) {
	t.Parallel()
	defer checkNotificationReasonsAreCopilotsAlone(t)
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("notification:permission_prompt")
	if code, body := p.post(`{"card":"permission","reason":"notification:permission_prompt","choice":"allow"}`); code != http.StatusOK {
		t.Fatalf("Allow on a Copilot permission prompt = %d %s, want 200", code, body)
	}
	if got := p.sent("1"); got != "1" {
		t.Errorf("Allow sent %q, want %q", got, "1")
	}
	p.needsYou("notification:permission_prompt")
	if code, body := p.post(`{"card":"permission","reason":"notification:permission_prompt","choice":"deny"}`); code != http.StatusOK {
		t.Fatalf("Deny on a Copilot permission prompt = %d %s, want 200", code, body)
	}
	if got := p.sent("1\x1b"); got != "1\x1b" {
		t.Errorf("Deny sent %q after Allow's %q, want one more Esc", got, "1")
	}
	// Copilot fires neither postToolUse nor agentStop after a deny, so no hook leaves needs_you.
	if got := p.reason(); got != "stop" {
		t.Errorf("the pane's reason after Deny = %q, want stop", got)
	}
}

func TestCopilotQuestionOptionTwoSendsDownThenEnterForTheNewestPendingQuestion(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", []conversation.Item{
		askItem("stale", true, "Old"), askItem("new", true, "Red", "Green", "Blue")})
	p.needsYou("question")
	if code, body := p.post(`{"card":"question","reason":"question","item":"stale","option":1}`); code != http.StatusConflict {
		t.Errorf("an answer to the stale question = %d %s, want 409", code, body)
	}
	if got := p.sent(""); got != "" {
		t.Errorf("the stale answer sent %q, want nothing", got)
	}
	if code, body := p.post(`{"card":"question","reason":"question","item":"new","option":2}`); code != http.StatusOK {
		t.Fatalf("option 2 of the newest question = %d %s, want 200", code, body)
	}
	if got := p.sent(downEnter); got != downEnter {
		t.Errorf("option 2 sent %q, want Down then Enter %q", got, downEnter)
	}
}

// ask_user leaves the pane on question, so this reason stands alone only for a dialog that is not ask_user's.
func TestCopilotElicitationDialogIsAnsweredInTheTerminal(t *testing.T) {
	t.Parallel()
	const body = `{"card":"question","reason":"notification:elicitation_dialog","item":"q","option":1}`
	p := newAnswerPane(t, "copilot", []conversation.Item{askItem("q", true, "Red", "Green")})
	p.needsYou("notification:elicitation_dialog")
	if code, msg := p.post(body); code != http.StatusConflict {
		t.Errorf("elicitation_dialog with a pending single-choice question = %d %s, want 409", code, msg)
	}
	if got := p.sent(""); got != "" {
		t.Errorf("elicitation_dialog sent %q, want nothing", got)
	}
}

// No key plan exists for a form: with no handle to answer through, it goes to the terminal, and says so.
func TestCopilotQuestionFormWithNoOptionsGetsNoKeys(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"an option": `{"card":"question","reason":"question","item":"q","option":1}`,
		"fields":    formBody("q", goodFields),
	} {
		p := newAnswerPane(t, "copilot", []conversation.Item{formItem("q")})
		p.needsYou("question")
		code, msg := p.post(body)
		if c, _ := errorBody(t, msg); code != http.StatusConflict || c != "answer_in_terminal" {
			t.Errorf("%s for a form with no handle = %d %s, want 409 answer_in_terminal", name, code, msg)
		}
		if got := p.sent(""); got != "" {
			t.Errorf("%s sent %q, want nothing", name, got)
		}
	}
}

func TestAPaneWithNoKeyMapIsNotCalledAClaudeCodePane(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "gemini", nil)
	p.needsYou("permission:Bash")
	code, msg := p.post(`{"card":"permission","reason":"permission:Bash","choice":"allow"}`)
	if code != http.StatusConflict || strings.Contains(msg, "Claude Code") {
		t.Errorf("a pane with no key map's answer = %d %s, want 409 with a harness-neutral reason", code, msg)
	}
}
