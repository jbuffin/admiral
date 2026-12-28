package ships

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/state"
)

const (
	stopID           = "0123456789abcdef"
	heldWords        = "Message held. Check the Terminal tab."
	unconfirmedWords = "Delivery unconfirmed. Check the Terminal tab before sending again."
)

// copilotScreen is a fake host whose panes show captured Copilot screens and change them as they are typed at.
type copilotScreen struct {
	sessionhost.SessionHost
	mu      sync.Mutex
	screen  string
	notes   int
	calls   []string
	onPaste func(text string) string
	onEnter func() string
}

func screenFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "keymap", "testdata", "copilot", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// boxHolding is the captured empty message box with text in it.
func boxHolding(t *testing.T, text string) string {
	t.Helper()
	lines := strings.Split(screenFile(t, "box-idle-empty"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == "❯" {
			lines[i] = "❯ " + strings.ReplaceAll(text, "\n", "\n  ")
			return strings.Join(lines, "\n")
		}
	}
	t.Fatal("no empty box in the capture")
	return ""
}

func (c *copilotScreen) Capture(context.Context, sessionhost.PaneID) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.screen, nil
}

func (c *copilotScreen) typed(call, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
	if call == "enter" {
		c.screen = c.onEnter()
	} else {
		c.screen = c.onPaste(text)
	}
}

func (c *copilotScreen) Paste(_ context.Context, _ sessionhost.PaneID, text string, _ bool) error {
	c.typed("paste", text)
	return nil
}

func (c *copilotScreen) SendText(_ context.Context, _ sessionhost.PaneID, text string) error {
	c.typed("text", text)
	return nil
}

func (c *copilotScreen) PasteMessage(_ context.Context, _ sessionhost.PaneID, text string) error {
	c.typed("paste", text)
	c.typed("enter", "")
	return nil
}

func (c *copilotScreen) SendKey(context.Context, sessionhost.PaneID, sessionhost.Key) error {
	c.typed("enter", "")
	return nil
}

func (c *copilotScreen) sent() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

type copilotRig struct {
	s    *Service
	host *copilotScreen
	pane sessionhost.PaneID
	mux  *http.ServeMux
	ctx  context.Context
}

// newCopilotRig is a Copilot ship at a finished turn, showing its empty message box. It is made inside a synctest
// bubble, so the waits for the screen take no real time.
func newCopilotRig(t *testing.T) *copilotRig {
	t.Helper()
	h := fakehost.New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	<-h.Ready()
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "pilot", Dir: t.TempDir(), Argv: []string{"copilot"}, Options: [][2]string{
		{"name", "pilot"}, {"harness", "copilot"}, {"state", "needs_you"}, {"reason", "stop"}, {sessionhost.OptStopID, stopID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// A hook writes these on the pane itself.
	for _, o := range [][2]string{{"state", "needs_you"}, {"reason", "stop"}, {sessionhost.OptStopID, stopID}} {
		if err := h.Hook(pane, sessionhost.Option{Name: o[0], Value: o[1]}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	empty := screenFile(t, "box-idle-empty")
	screen := &copilotScreen{SessionHost: h, screen: empty,
		onPaste: func(text string) string { return boxHolding(t, text) },
		onEnter: func() string { return empty }}
	home := t.TempDir()
	r := &copilotRig{host: screen, pane: pane, ctx: ctx, mux: http.NewServeMux(),
		s: &Service{RiskAccepted: acceptAll, Host: screen, State: st, Hub: server.NewHub(),
			Launcher: &launcher.Launcher{Home: home, Config: func() *config.Config { return &config.Config{} }}}}
	t.Cleanup(r.s.settleWG.Wait)
	r.mux.HandleFunc("POST /api/ships/{session}/messages", r.s.serveSendInput)
	r.mux.HandleFunc("POST /api/ships/{session}/crew/{name}/messages", r.s.serveSendInput)
	r.mux.HandleFunc("POST /api/ships/{session}/next", r.s.serveNext)
	return r
}

func (r *copilotRig) post(path, text string) (int, string) {
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/ships/pilot"+path, strings.NewReader(`{"text":"`+text+`"}`)))
	return w.Code, w.Body.String()
}

func (r *copilotRig) option(t *testing.T, name string) string {
	t.Helper()
	v, err := r.s.readPaneOption(r.ctx, r.pane, name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (r *copilotRig) unanswered(t *testing.T) {
	t.Helper()
	if got := r.option(t, sessionhost.OptStopAnswered); got != "" {
		t.Errorf("the stop is marked answered %q, want it unanswered", got)
	}
}

func TestAMessageToACopilotShipIsHeldUnlessItsMessageBoxIsReady(t *testing.T) {
	for name, set := range map[string]func(*testing.T, *copilotRig){
		"model picker": func(t *testing.T, r *copilotRig) { r.host.screen = screenFile(t, "nobox-model") },
		"certificate dialog": func(t *testing.T, r *copilotRig) {
			r.host.screen = screenFile(t, "nobox-cert-dialog")
		},
		"a draft in the box": func(t *testing.T, r *copilotRig) { r.host.screen = boxHolding(t, "half a thought") },
		"a prompt the box hides": func(t *testing.T, r *copilotRig) {
			r.s.CopilotPromptOpen = func(string) bool { return true }
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				set(t, r)

				code, body := r.post("/messages", "carry on")

				if code != http.StatusBadGateway || !strings.Contains(body, heldWords) {
					t.Errorf("answered %d %s, want 502 and %q", code, body, heldWords)
				}
				if got := r.host.sent(); len(got) != 0 {
					t.Errorf("the pane was sent %v, want nothing", got)
				}
				r.unanswered(t)
			})
		})
	}
}

// Without a server an open request holds the message; when the prompts can't be read, the screen decides.
func TestACopilotMessageWithoutAServerGoesByTheTranscriptThenTheScreen(t *testing.T) {
	open := conversation.Prompts{Known: true, Open: []conversation.Prompt{{Request: "r"}}}
	for name, c := range map[string]struct {
		prompts conversation.Prompts
		screen  string
		sent    bool
	}{
		"a request is open":                  {open, "", false},
		"a request is open among unread":     {conversation.Prompts{Open: open.Open}, "", false},
		"unknown, at the message box":        {conversation.Prompts{}, "", true},
		"unknown, at a picker":               {conversation.Prompts{}, "nobox-model", false},
		"none open, whatever the tail shows": {conversation.Prompts{Known: true}, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.s.TranscriptPrompts = func(string, string) (conversation.Prompts, bool) { return c.prompts, true }
				r.s.CopilotPromptOpen = func(string) bool { return true }
				if c.screen != "" {
					r.host.screen = screenFile(t, c.screen)
				}

				code, body := r.post("/messages", "carry on")

				if got := len(r.host.sent()) > 0; got != c.sent || (code == http.StatusOK) != c.sent {
					t.Errorf("answered %d %s and typed %v, want typed = %v", code, body, r.host.sent(), c.sent)
				}
			})
		})
	}
}

func TestADialogOpenedByTheTimeOfEnterGetsNoEnter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.onPaste = func(string) string { return screenFile(t, "nobox-permission") }

		code, body := r.post("/messages", "carry on")

		if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
		}
		if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
			t.Errorf("the pane was sent %v, want the paste alone", got)
		}
		r.unanswered(t)
	})
}

func TestAMessageACopilotShipTookIsSentAndAnswersItsStop(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		set  func(*testing.T, *copilotRig)
	}{
		"at a finished turn": {"carry on", func(*testing.T, *copilotRig) {}},
		"mid-turn": {"carry on", func(t *testing.T, r *copilotRig) {
			r.host.screen = screenFile(t, "box-working-empty")
			r.host.onEnter = func() string { return screenFile(t, "box-working-queued-empty") }
		}},
		"a slash command with its hint": {"/compact", func(t *testing.T, r *copilotRig) {
			r.host.onPaste = func(string) string { return boxHolding(t, "/compact [focus]") }
		}},
		"the box gone, the prompt written": {"carry on", func(t *testing.T, r *copilotRig) {
			r.host.onEnter = func() string { return screenFile(t, "nobox-permission") }
			r.s.CopilotDelivery = func(string, string) func(string) bool {
				return func(text string) bool { return text == "carry on" }
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				tc.set(t, r)

				code, body := r.post("/messages", tc.text)

				if code != http.StatusOK {
					t.Errorf("answered %d %s, want 200", code, body)
				}
				if got := r.host.sent(); !slices.Equal(got, []string{"paste", "enter"}) {
					t.Errorf("the pane was sent %v, want one paste and one Enter", got)
				}
				if got := r.option(t, sessionhost.OptStopAnswered); got != stopID {
					t.Errorf("the stop answered is %q, want the ship's", got)
				}
			})
		})
	}
}

// Copilot wraps what the box holds, and shows only the last rows of what is taller than the box's room.
func TestAMessageTheBoxWrapsOrShowsTheEndOfIsSent(t *testing.T) {
	long := strings.Repeat("filler words with no newline at all, ", 140) + "reply with only the word ok"
	for name, tc := range map[string]struct {
		text  string
		shown func(*testing.T) string
	}{
		"a slash command over two rows": {"/review the change and say what is wrong with it", func(t *testing.T) string {
			return boxHolding(t, "/review the change and say\nwhat is wrong with it")
		}},
		"only the end of a long message": {long, func(t *testing.T) string { return screenFile(t, "box-paste-windowed") }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.onPaste = func(string) string { return tc.shown(t) }

				code, body := r.post("/messages", tc.text)

				if code != http.StatusOK {
					t.Errorf("answered %d %s, want 200", code, body)
				}
				if got := r.host.sent(); !slices.Equal(got, []string{"paste", "enter"}) {
					t.Errorf("the pane was sent %v, want the paste and one Enter", got)
				}
			})
		})
	}
}

// A box that shows the start of the text has not taken all of it.
func TestAMessageTheBoxShowsOnlyTheStartOfGetsNoEnter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.onPaste = func(string) string { return boxHolding(t, "carry on with\nthe") }

		code, body := r.post("/messages", "carry on with the work")

		if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
		}
		if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
			t.Errorf("the pane was sent %v, want the paste alone", got)
		}
	})
}

func TestAMessageWithNoSignOfDeliveryIsUnconfirmedAndNotResent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.onEnter = func() string { return boxHolding(t, "carry on") }

		code, body := r.post("/messages", "carry on")

		if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
		}
		if got := r.host.sent(); !slices.Equal(got, []string{"paste", "enter"}) {
			t.Errorf("the pane was sent %v, want one paste and one Enter", got)
		}
		r.unanswered(t)
	})
}

func TestAMessageToACopilotCrewBoatShowingADialogIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		if _, err := r.host.StartPane(r.ctx, "pilot", sessionhost.PaneSpec{Name: "scout", Harness: "copilot", Dir: t.TempDir(), Env: map[string]string{"PATH": "/bin"}, Command: []string{"copilot"}}); err != nil {
			t.Fatal(err)
		}
		r.host.screen = screenFile(t, "nobox-question")

		code, body := r.post("/crew/scout/messages", "carry on")

		if code != http.StatusBadGateway || !strings.Contains(body, heldWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, heldWords)
		}
		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the boat was sent %v, want nothing", got)
		}
	})
}

func TestTheNextStepIsHeldWhileADialogIsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.screen = screenFile(t, "nobox-model")

		code, body := r.post("/next", "carry on")

		if code != http.StatusBadGateway || !strings.Contains(body, heldWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, heldWords)
		}
		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the pane was sent %v, want nothing", got)
		}
		r.unanswered(t)
	})
}

func TestAnAnswerToACopilotStopMarksItOnlyOnceSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.screen = screenFile(t, "nobox-model")
		answer := StopAnswer{StopID: stopID, Reason: "stop", Text: "carry on"}

		err := r.s.AnswerStop(r.ctx, "pilot", answer)

		if err == nil || err.Error() != heldWords {
			t.Errorf("answering over a dialog: %v, want %q", err, heldWords)
		}
		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the pane was sent %v, want nothing", got)
		}
		r.unanswered(t)

		r.host.screen = screenFile(t, "box-idle-empty")
		if err := r.s.AnswerStop(r.ctx, "pilot", answer); err != nil {
			t.Fatal(err)
		}
		if got := r.option(t, sessionhost.OptStopAnswered); got != stopID {
			t.Errorf("the stop answered is %q, want the ship's", got)
		}
	})
}

func TestAnAdmiralBotMessageIsKeptWhileHeldAndNeverTypedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.screen = screenFile(t, "nobox-model")
		if err := r.s.State.AddAdmiralBotMessage("pilot", "", "m1", "carry on", r.s.now()); err != nil {
			t.Fatal(err)
		}
		status := func() string { return r.s.State.AdmiralBotMessages("pilot")[0].Status }

		r.s.deliverMessage("pilot")

		if got := status(); got != state.MessageWaiting {
			t.Errorf("held over a dialog, the message is %q, want waiting", got)
		}
		r.host.screen = screenFile(t, "box-idle-empty")
		r.host.onEnter = func() string { return screenFile(t, "box-idle-empty") }
		r.host.onPaste = func(string) string { return screenFile(t, "nobox-permission") }

		r.s.deliverMessage("pilot")
		r.host.screen = screenFile(t, "box-idle-empty")
		r.s.deliverMessage("pilot")

		if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
			t.Errorf("the pane was sent %v, want the message once", got)
		}
		if got := status(); got != "unconfirmed" {
			t.Errorf("the message is %q, want unconfirmed", got)
		}
		r.unanswered(t)
	})
}

func TestAHeldPromptToFixPRsNeitherMoorsNorCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.screen = screenFile(t, "nobox-model")
		sess, ok := r.s.find("pilot")
		if !ok {
			t.Fatal("no ship")
		}

		delivered := r.s.promptResolve(r.ctx, sess, &openState{}, "fix the conflicts")

		if !delivered {
			t.Error("a held prompt asks for the ship to be moored")
		}
		if got := r.s.runState(sess).resolvePrompts; got != 0 {
			t.Errorf("%d prompts counted, want none", got)
		}
		r.unanswered(t)
	})
}

func TestAReturnPromptThatMayNotHaveArrivedDoesNotStopTheShip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		if err := r.s.setSessionOptions(r.ctx, "pilot", map[string]string{sessionhost.OptReturning: "queued"}); err != nil {
			t.Fatal(err)
		}
		r.host.onPaste = func(string) string { return screenFile(t, "nobox-permission") }

		r.s.sendReturnPrompt("pilot")

		sess, ok := r.s.find("pilot")
		if !ok {
			t.Fatal("no ship")
		}
		if got := sess.Options[sessionhost.OptReturning]; got != "" {
			t.Errorf("the ship's return is %q, want it off", got)
		}
		if got, want := r.option(t, sessionhost.OptUnsent), "Return to port: "+unconfirmedWords; got != want {
			t.Errorf("the ship says %q, want %q", got, want)
		}
	})
}

func TestAHandPromptThatMayNotHaveArrivedFailsTheHand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		if err := r.s.setSessionOptions(r.ctx, "pilot", map[string]string{sessionhost.OptHanding: "queued"}); err != nil {
			t.Fatal(err)
		}
		r.host.onPaste = func(string) string { return screenFile(t, "nobox-permission") }
		sess, ok := r.s.find("pilot")
		if !ok {
			t.Fatal("no ship")
		}
		e := &handEntry{id: "h1"}
		r.s.hands.Store("pilot", e)

		r.s.sendHandPrompt(sess, e)

		sess, _ = r.s.find("pilot")
		if sess.Options[sessionhost.OptHanding] != "" || sess.Options[sessionhost.OptHandFailed] == "" {
			t.Errorf("handing %q, failed %q; want the hand failed", sess.Options[sessionhost.OptHanding], sess.Options[sessionhost.OptHandFailed])
		}
	})
}

func TestATypedResumeDoesNotWaitForASendInProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		mu := r.s.paneLock(r.pane)
		mu.Lock()
		defer mu.Unlock()

		_, typed, err := r.s.TypeResume("pilot", "carry on")

		if typed || err == nil || err.Error() != heldWords {
			t.Errorf("typed %v, %v; want it held", typed, err)
		}
	})
}

// A command that opens a picker leaves no box and writes no prompt, so nothing shows it arrived.
func TestASlashCommandThatOpensAPickerIsUnconfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.onEnter = func() string { return screenFile(t, "nobox-model") }

		code, body := r.post("/messages", "/model")

		if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
		}
	})
}

func (r *copilotRig) hook(t *testing.T, pane sessionhost.PaneID, reason, state string) {
	t.Helper()
	if err := r.host.SessionHost.(*fakehost.Host).Hook(pane, sessionhost.StateOptions(reason, false, state)...); err != nil {
		t.Error(err)
	}
}

func (r *copilotRig) boat(t *testing.T) sessionhost.PaneID {
	t.Helper()
	return r.boatOf(t, "copilot")
}

func (r *copilotRig) boatOf(t *testing.T, harness string) sessionhost.PaneID {
	t.Helper()
	pane, err := r.host.StartPane(r.ctx, "pilot", sessionhost.PaneSpec{Name: "scout", Harness: harness, Dir: t.TempDir(), Env: map[string]string{"PATH": "/bin"}, Command: []string{"copilot"}})
	if err != nil {
		t.Fatal(err)
	}
	return pane
}

// Delivery is waited for, so the turn the message started may already wait on a prompt of its own.
func TestASentMessageClearsOnlyTheStopItWasTypedAt(t *testing.T) {
	for name, tc := range map[string]struct {
		working, boat, permission, unmarked bool
		harness, want                       string
	}{
		"the stop it answered":                    {want: "working"},
		"a prompt opened after a stop":            {permission: true, want: "needs_you"},
		"a prompt opened mid-turn":                {working: true, permission: true, want: "needs_you"},
		"a prompt opened on a boat":               {boat: true, permission: true, want: "needs_you"},
		"the stop a boat was at is still cleared": {boat: true, want: "working"},
		"an idle ship no hook has marked":         {unmarked: true, want: "working"},
		"a Codex ship at a stop":                  {harness: "codex", want: "working"},
		"a Codex boat at a stop":                  {harness: "codex", boat: true, want: "working"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				pane, path := r.pane, "/messages"
				if tc.harness != "" && !tc.boat {
					if err := r.s.Host.SetOptions(r.ctx, sessionhost.Target{Session: "pilot"}, []sessionhost.Option{{Name: "harness", Value: tc.harness}}); err != nil {
						t.Fatal(err)
					}
				}
				if tc.unmarked {
					r.hook(t, pane, "", "")
					if err := r.s.Host.SetOptions(r.ctx, sessionhost.Target{Session: "pilot"}, []sessionhost.Option{
						{Name: "state"}, {Name: "reason"}, {Name: "launched", Value: time.Now().Add(-time.Hour).Format(time.RFC3339)},
						{Name: "activity", Value: time.Now().Format(time.RFC3339)},
					}); err != nil {
						t.Fatal(err)
					}
				}
				if tc.boat {
					pane, path = r.boatOf(t, cmp.Or(tc.harness, "copilot")), "/crew/scout/messages"
					r.hook(t, pane, "stop", "needs_you")
				}
				if tc.working {
					r.hook(t, pane, "", "working")
				}
				empty := screenFile(t, "box-idle-empty")
				r.host.onEnter = func() string {
					if tc.permission {
						r.hook(t, pane, "permission:shell", "needs_you")
					}
					return empty
				}

				code, body := r.post(path, "carry on")

				if code != http.StatusOK {
					t.Fatalf("answered %d %s, want 200", code, body)
				}
				if got, err := r.s.readPaneOption(r.ctx, pane, "state"); err != nil || got != tc.want {
					t.Errorf("the state is %q (%v), want %q", got, err, tc.want)
				}
			})
		})
	}
}

// A second prompt can open beside an answered one while the send is waiting for delivery.
func TestAMessageToAWorkingShipLeavesAnOvertakenPromptToBeRaised(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		overtaken := new(atomic.Int64)
		r.s.ServerOvertaken = func(string) (int64, string, bool) {
			mark := overtaken.Load()
			return mark, "req-2", mark != 0
		}
		r.hook(t, r.pane, "", "working")
		empty := screenFile(t, "box-idle-empty")
		r.host.onEnter = func() string {
			overtaken.Store(1)
			r.hook(t, r.pane, "", "working")
			return empty
		}

		if code, body := r.post("/messages", "carry on"); code != http.StatusOK {
			t.Fatalf("answered %d %s, want 200", code, body)
		}
		if err := r.s.Host.SyncSession(r.ctx, "pilot"); err != nil {
			t.Fatal(err)
		}
		r.s.restoreOvertakenStops()

		if got := r.option(t, "state"); got != "needs_you" {
			t.Errorf("the state is %q, want needs_you for the open prompt", got)
		}
	})
}

func TestAnActorsAnswerCannotHideACommandBehindAControlCharacter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)

		err := r.s.AnswerStop(actor.WithFleet(r.ctx, "work"), "pilot", StopAnswer{StopID: stopID, Reason: "stop", Text: "\u0080/allow-all"})

		if err == nil || !strings.Contains(err.Error(), "harness command") {
			t.Errorf("answering: %v, want it refused as a harness command", err)
		}
		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the pane was sent %v, want nothing", got)
		}
	})
}

// Only a box at its full height on a screen of known height shows the end of text it holds all of.
func TestTheEndOfATextInABoxThatCannotHaveScrolledGetsNoEnter(t *testing.T) {
	long := strings.Repeat("filler words with no newline at all, ", 140) + "reply with only the word ok"
	for name, tc := range map[string]struct {
		text  string
		shown func(*testing.T) string
	}{
		"a short box": {"do not delete the logs, only list them", func(t *testing.T) string {
			return boxHolding(t, "delete the logs,\nonly list them")
		}},
		"a screen of another height": {long, func(t *testing.T) string {
			return strings.SplitN(screenFile(t, "box-paste-windowed"), "\n", 6)[5]
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.onPaste = func(string) string { return tc.shown(t) }

				code, body := r.post("/messages", tc.text)

				if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
					t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
				}
				if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
					t.Errorf("the pane was sent %v, want the paste alone", got)
				}
			})
		})
	}
}

func TestAPromptAdmiralIsToldOfAfterThePasteGetsNoEnter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.s.CopilotPromptOpen = func(string) bool { return len(r.host.sent()) > 0 }

		code, body := r.post("/messages", "carry on")

		if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
			t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
		}
		if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
			t.Errorf("the pane was sent %v, want the paste alone", got)
		}
	})
}

func TestACollapsedPasteIsSentOnlyWhenItsLineCountIsTheTexts(t *testing.T) {
	for name, tc := range map[string]struct {
		shown string
		code  int
		sent  []string
	}{
		"the same count": {"[Paste #1 - 3 lines]", http.StatusOK, []string{"paste", "enter"}},
		"another count":  {"[Paste #1 - 2 lines]", http.StatusBadGateway, []string{"paste"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.onPaste = func(string) string { return boxHolding(t, tc.shown) }

				code, body := r.post("/messages", `one\ntwo\nthree`)

				if code != tc.code || !slices.Equal(r.host.sent(), tc.sent) {
					t.Errorf("answered %d %s having sent %v, want %d and %v", code, body, r.host.sent(), tc.code, tc.sent)
				}
			})
		})
	}
}

func TestAHeldAdmiralBotMessageIsNeverSavedAsDelivered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.host.screen = screenFile(t, "nobox-model")
		if err := r.s.State.AddAdmiralBotMessage("pilot", "", "m1", "carry on", r.s.now()); err != nil {
			t.Fatal(err)
		}
		var seen []string
		r.s.CopilotPromptOpen = func(string) bool {
			seen = append(seen, r.s.State.AdmiralBotMessages("pilot")[0].Status)
			return false
		}

		r.s.deliverMessage("pilot")

		if !slices.Equal(seen, []string{state.MessageWaiting}) {
			t.Errorf("the message read %v while the box was looked at, want it waiting throughout", seen)
		}
	})
}

const fixPR = "https://github.com/acme/widgets/pull/9"

// conflicted is the rig's ship done on a PR with a conflict, ready for the automatic moor.
func (r *copilotRig) conflicted() *pollGitHub {
	g := &pollGitHub{}
	g.set(fixPR, moor.Status{State: "OPEN", Mergeable: "CONFLICTING"})
	r.s.GitHub = func(string) moor.GitHub { return g }
	r.s.open = map[string]*openState{"pilot": {result: "done", prs: []string{fixPR}}}
	return g
}

func (r *copilotRig) pass() {
	r.s.autoMoor(r.ctx)
	r.s.settleWG.Wait()
}

func (r *copilotRig) asked(g *pollGitHub) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

func TestAHeldPromptToFixPRsReadsGitHubOnceUntilTheBoxIsFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		g := r.conflicted()
		var log strings.Builder
		r.s.Log = &log
		r.host.screen = screenFile(t, "nobox-model")

		r.pass()
		once := r.asked(g)
		for range 4 {
			r.pass()
		}

		if got := r.asked(g); once == 0 || got != once {
			t.Errorf("GitHub was asked %d times over five passes, %d over the first", got, once)
		}
		if got := strings.Count(log.String(), heldWords); got != 1 {
			t.Errorf("the hold was logged %d times, want once:\n%s", got, log.String())
		}
		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the pane was sent %v, want nothing", got)
		}

		r.host.screen = screenFile(t, "box-idle-empty")
		r.pass()
		r.pass()

		if got := r.asked(g); got != 2*once {
			t.Errorf("GitHub was asked %d times, want a fresh read once the box is free (%d)", got, 2*once)
		}
		if got := r.host.sent(); !slices.Equal(got, []string{"paste", "enter"}) {
			t.Errorf("the pane was sent %v, want the prompt once", got)
		}
	})
}

func TestAParkedPromptToFixPRsKeepsNoAdmiralBotMessageWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		r.conflicted()
		r.reported(t)
		r.host.screen = screenFile(t, "nobox-model")
		r.pass()
		if err := r.s.State.AddAdmiralBotMessage("pilot", "", "m1", "carry on", r.s.now()); err != nil {
			t.Fatal(err)
		}
		r.host.screen = screenFile(t, "box-idle-empty")
		r.host.onEnter = func() string { return screenFile(t, "box-idle-empty") }

		r.s.advanceMessages()
		r.s.settleWG.Wait()

		if got := r.s.State.AdmiralBotMessages("pilot")[0].Status; got != state.MessageDelivered {
			t.Errorf("the message is %q once the box is free, want delivered", got)
		}
	})
}

// reported gives the ship the report its open PRs were read from.
func (r *copilotRig) reported(t *testing.T) {
	t.Helper()
	_, path, _, ok := r.s.shipFiles("pilot")
	if !ok {
		t.Fatal("the ship has no files")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("done"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp, ok := r.s.stampOf("pilot")
	if !ok {
		t.Fatal("no report")
	}
	r.s.open["pilot"].stamp = stamp
}

func TestAHeldPromptToFixPRsIsDroppedOnceOutOfDate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		g := r.conflicted()
		r.host.screen = screenFile(t, "nobox-model")
		r.pass()

		g.set(fixPR, moor.Status{State: "OPEN", Mergeable: "MERGEABLE"})
		r.host.screen = screenFile(t, "box-idle-empty")
		r.pass()
		r.pass()

		if got := r.host.sent(); len(got) != 0 {
			t.Errorf("the pane was sent %v, want nothing", got)
		}
		if _, ok := r.s.find("pilot"); ok {
			t.Error("the ship is still running, want it moored")
		}
	})
}

func TestAnUnconfirmedPromptToFixPRsIsShownAndNeitherRetypedNorMoored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		g := r.conflicted()
		r.host.onPaste = func(string) string { return screenFile(t, "nobox-permission") }

		r.pass()
		once := r.asked(g)
		r.host.screen = screenFile(t, "box-idle-empty")
		r.pass()
		r.pass()

		if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
			t.Errorf("the pane was sent %v, want the prompt once", got)
		}
		if got := r.asked(g); got != once {
			t.Errorf("GitHub was asked %d times, want %d", got, once)
		}
		sess, ok := r.s.find("pilot")
		if !ok {
			t.Fatal("the ship was moored")
		}
		if r.s.aboutToEnd(sess) {
			t.Error("the ship reads as about to end")
		}
		want := "The prompt to fix its PRs: " + unconfirmedWords
		if i := slices.IndexFunc(r.s.List(), func(sh Ship) bool { return sh.Name == "pilot" }); i < 0 || r.s.List()[i].Unsent != want {
			t.Errorf("the ship does not say %q", want)
		}
		r.hook(t, r.pane, "", "working")
		if got := r.option(t, sessionhost.OptUnsent); got != "" {
			t.Errorf("after its next turn starts the ship still says %q", got)
		}
	})
}

func TestATypedPromptKeepsAPromptThatOpenedWhileItWasTyped(t *testing.T) {
	for name, send := range map[string]func(*testing.T, *copilotRig){
		"return to port": func(_ *testing.T, r *copilotRig) { r.s.sendReturnPrompt("pilot") },
		"hand to Commodore": func(t *testing.T, r *copilotRig) {
			sess, ok := r.s.find("pilot")
			if !ok {
				t.Fatal("no ship")
			}
			e := &handEntry{id: "h1"}
			r.s.hands.Store("pilot", e)
			r.s.sendHandPrompt(sess, e)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				if err := r.s.setSessionOptions(r.ctx, "pilot", map[string]string{sessionhost.OptReturning: "queued", sessionhost.OptHanding: "queued"}); err != nil {
					t.Fatal(err)
				}
				empty := screenFile(t, "box-idle-empty")
				r.host.onEnter = func() string {
					r.hook(t, r.pane, "permission:shell", "needs_you")
					return empty
				}

				send(t, r)

				if got := r.option(t, "state"); got != "needs_you" {
					t.Errorf("the state is %q, want needs_you", got)
				}
				if got := r.host.sent(); len(got) != 2 || got[1] != "enter" {
					t.Errorf("the pane was sent %v, want the prompt typed", got)
				}
			})
		})
	}
}

// winScreen is a pane as Copilot draws it on Windows.
func winScreen(height int, footer string, rows ...string) string {
	lines := []string{"╻" + strings.Repeat("▄", 60)}
	for _, row := range rows {
		lines = append(lines, strings.TrimRight("┃ "+row, " "))
	}
	lines = append(lines, "╹"+strings.Repeat("▀", 60), footer)
	return strings.Repeat("\n", height-len(lines)) + strings.Join(lines, "\n")
}

// bySidebar is the pane with Copilot's sidebar open to its left.
func bySidebar(screen string) string {
	return "        │" + strings.ReplaceAll(screen, "\n", "\n        │")
}

const (
	winFooter        = " Interactive · Manual Approval · @ files/sessions · # issues"
	winShellFooter   = " ← open sidebar · Shell · Manual Approval  · esc exit shell"
	winSidebarFooter = " ← use sidebar · → close sidebar"
	winWorkingFooter = " ◎ Working · 109 B ctrl+c interrupt"
	winFocusedFooter = " → focus timeline"
	winPlanFooter    = " ← open sidebar · Plan · Manual Approval · / commands"
	winAutoFooter    = " ← open sidebar · Autopilot · Manual Approval · / commands"
	winShellWorking  = " Shell · Manual Approval · ◎ Working · 97 B ctrl+c interrupt"
)

func TestAMessageIsSentIntoTheWindowsBox(t *testing.T) {
	var words []string
	for i := range 200 {
		words = append(words, fmt.Sprintf("w%04d", i))
	}
	var rows []string
	for chunk := range slices.Chunk(words, 10) {
		rows = append(rows, strings.Join(chunk, " "))
	}
	const said = "say only the word ok"
	box := func(footer string, rows ...string) string { return winScreen(24, footer, rows...) }
	beside := func(footer string, rows ...string) string { return bySidebar(box(footer, rows...)) }
	for name, tc := range map[string]struct{ text, before, pasted, after string }{
		"a short message": {said, box(winFooter, ""), box(winFooter, said), box(winFooter, "")},
		// Copilot drops the sidebar's words from the footer once the box holds text.
		"beside the sidebar":               {said, beside(winSidebarFooter, ""), beside(winFooter, said), beside(winSidebarFooter, "")},
		"beside a sidebar, then working":   {said, beside(winSidebarFooter, ""), beside(winFooter, said), beside(winWorkingFooter, "")},
		"while Copilot works":              {said, box(winWorkingFooter, ""), box(winWorkingFooter, said), box(winWorkingFooter, "")},
		"one that scrolls a 24-row screen": {strings.Join(words, " "), box(winFooter, ""), box(winFooter, rows[len(rows)-10:]...), box(winFooter, "")},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.screen = tc.before
				r.host.onPaste = func(string) string { return tc.pasted }
				r.host.onEnter = func() string { return tc.after }

				code, body := r.post("/messages", tc.text)

				if code >= 300 {
					t.Errorf("answered %d %s, want it sent", code, body)
				}
				if got := r.host.sent(); !slices.Equal(got, []string{"paste", "enter"}) {
					t.Errorf("the pane was sent %v, want the paste and one Enter", got)
				}
			})
		})
	}
}

// A send that stopped before Enter leaves its text in the box.
func TestTheSameTextLeftInABoxThatNamesItsModeIsSent(t *testing.T) {
	for name, left := range map[string]string{
		"beside the sidebar": bySidebar(winScreen(24, winFooter, "dir")),
		"in Plan mode":       winScreen(24, winPlanFooter, "dir"),
		"in Autopilot mode":  winScreen(24, winAutoFooter, "dir"),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.screen = left
				r.host.onEnter = func() string { return winScreen(24, winFooter, "") }

				code, body := r.post("/messages", "dir")

				if code >= 300 || !slices.Equal(r.host.sent(), []string{"enter"}) {
					t.Errorf("answered %d %s having sent %v, want one Enter", code, body, r.host.sent())
				}
			})
		})
	}
}

func TestAMessageThatCouldRunAsAShellLineIsHeld(t *testing.T) {
	for name, tc := range map[string]struct{ text, screen string }{
		"an empty box in shell mode":           {"dir", winScreen(24, winShellFooter, "Execute shell command")},
		"an empty shell box by the sidebar":    {"dir", bySidebar(winScreen(24, winSidebarFooter, "Execute shell command"))},
		"shell mode already holding that text": {"dir", winScreen(24, winShellFooter, "dir")},
		"shell mode by the sidebar":            {"dir", bySidebar(winScreen(24, winShellWorking, "dir"))},
		// Text with the sidebar's own words under it is a half-drawn screen that says no mode.
		"text already under the sidebar's words": {"dir", bySidebar(winScreen(24, winSidebarFooter, "dir"))},
		"text already under no mode":             {"dir", winScreen(24, winWorkingFooter, "dir")},
		"the sidebar holding the keys":           {"dir", bySidebar(winScreen(24, winFocusedFooter, ""))},
		"work beside the sidebar":                {"dir", bySidebar(winScreen(24, winSidebarFooter+" · ◎ Working ctrl+c interrupt", ""))},
		"a message that starts shell mode":       {"!dir", winScreen(24, winFooter, "")},
		"one behind spaces, beside the sidebar":  {"  !dir", bySidebar(winScreen(24, winSidebarFooter, ""))},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.screen = tc.screen
				r.host.onPaste = func(string) string { return winScreen(24, winFooter, strings.TrimSpace(tc.text)) }

				code, body := r.post("/messages", tc.text)

				if code != http.StatusBadGateway || !strings.Contains(body, heldWords) {
					t.Errorf("answered %d %s, want 502 and %q", code, body, heldWords)
				}
				if got := r.host.sent(); len(got) != 0 {
					t.Errorf("the pane was sent %v, want nothing", got)
				}
			})
		})
	}
}

func TestABoxThatStopsBeingAMessageBoxAsTheTextGoesInGetsNoEnter(t *testing.T) {
	beside := func(footer, row string) string { return bySidebar(winScreen(24, footer, row)) }
	for name, tc := range map[string]struct{ before, pasted string }{
		"into shell mode":                     {winScreen(24, winFooter, ""), winScreen(24, winShellFooter, "dir")},
		"into shell mode by the sidebar":      {beside(winSidebarFooter, ""), beside(winShellWorking, "dir")},
		"the keys going to the sidebar":       {beside(winSidebarFooter, ""), beside(winFocusedFooter, "dir")},
		"no mode named beside the sidebar":    {beside(winSidebarFooter, ""), beside(winSidebarFooter, "dir")},
		"work that names no mode by the side": {beside(winSidebarFooter, ""), beside(winWorkingFooter, "dir")},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newCopilotRig(t)
				r.host.screen = tc.before
				r.host.onPaste = func(string) string { return tc.pasted }

				code, body := r.post("/messages", "dir")

				if code != http.StatusBadGateway || !strings.Contains(body, unconfirmedWords) {
					t.Errorf("answered %d %s, want 502 and %q", code, body, unconfirmedWords)
				}
				if got := r.host.sent(); !slices.Equal(got, []string{"paste"}) {
					t.Errorf("the pane was sent %v, want the paste and no Enter", got)
				}
			})
		})
	}
}

func TestAHeldReturnPromptSaysWhyOnceAndIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCopilotRig(t)
		if err := r.s.setSessionOptions(r.ctx, "pilot", map[string]string{sessionhost.OptReturning: "queued"}); err != nil {
			t.Fatal(err)
		}
		empty := r.host.screen
		r.host.screen = screenFile(t, "nobox-permission")

		r.s.sendReturnPrompt("pilot")
		r.s.sendReturnPrompt("pilot")

		if got, want := r.option(t, sessionhost.OptUnsent), "Return to port: "+heldWords; got != want {
			t.Errorf("the ship says %q, want %q", got, want)
		}
		if got := r.host.noted(); got != 1 {
			t.Errorf("the note was written %d times, want once", got)
		}
		sess, ok := r.s.find("pilot")
		if !ok || sess.Options[sessionhost.OptReturning] != "queued" {
			t.Errorf("the ship's return is %q, %v; want it still queued", sess.Options[sessionhost.OptReturning], ok)
		}
		r.host.screen = empty

		r.s.sendReturnPrompt("pilot")

		if got := r.host.sent(); !slices.Equal(got, []string{"text", "enter"}) {
			t.Errorf("the pane was sent %v, want the prompt once", got)
		}
		if got := r.option(t, sessionhost.OptUnsent); got != "" {
			t.Errorf("the ship still says %q after the prompt went in", got)
		}
	})
}

// noted is how many times a note of an unsent prompt was written.
func (c *copilotScreen) noted() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.notes
}

func (c *copilotScreen) SetOptions(ctx context.Context, target sessionhost.Target, options []sessionhost.Option) error {
	for _, o := range options {
		if o.Name == sessionhost.OptUnsent {
			c.mu.Lock()
			c.notes++
			c.mu.Unlock()
		}
	}
	return c.SessionHost.SetOptions(ctx, target, options)
}
