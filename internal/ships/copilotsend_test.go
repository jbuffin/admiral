package ships

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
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
		"a slash command with its hint": {"/model", func(t *testing.T, r *copilotRig) {
			r.host.onPaste = func(string) string { return boxHolding(t, "/model [model]") }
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
