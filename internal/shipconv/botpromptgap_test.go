// AdmiralBot's words are marked from the moment Admiral sends them, before the outcome log holds the record.
package shipconv

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/testexe"
)

// heldLog is an outcome log that writes nothing until release is called.
func heldLog(t *testing.T, home string) (w *outcomes.Writer, release func()) {
	t.Helper()
	gate := make(chan struct{})
	release = sync.OnceFunc(func() { close(gate) })
	w = outcomes.New(filepath.Join(home, "outcomes"), t.Logf)
	w.Now = func() time.Time {
		<-gate
		return time.Now()
	}
	t.Cleanup(func() {
		release()
		w.Close()
	})
	return w, release
}

// sendingShip is a claude ship "s" whose turn has ended, in a real ships service over a fake host.
type sendingShip struct {
	f       *fixture
	mux     *http.ServeMux
	release func()
	log     *outcomes.Writer
	failing *atomic.Value // the host call that fails: "SendText", "SendKey" or ""
}

type brittleHost struct {
	sessionhost.SessionHost
	failing *atomic.Value
}

func (h brittleHost) SendText(ctx context.Context, pane sessionhost.PaneID, text string) error {
	if h.failing.Load() == "SendText" {
		return errors.New("the pane took nothing")
	}
	return h.SessionHost.SendText(ctx, pane, text)
}

func (h brittleHost) SendKey(ctx context.Context, pane sessionhost.PaneID, key sessionhost.Key) error {
	if h.failing.Load() == "SendKey" {
		return errors.New("Enter was lost")
	}
	return h.SessionHost.SendKey(ctx, pane, key)
}

func newSendingShip(t *testing.T) *sendingShip {
	t.Helper()
	f := newFixture(t)
	r := newBotRig(t, f)
	host := fakehost.New()
	ctx := tmuxtest.Go(t, host.Run)
	<-host.Ready()
	if _, err := host.StartSession(ctx, sessionhost.SessionSpec{Name: "s", Dir: t.TempDir(), Argv: []string{"claude"},
		Options: [][2]string{{"name", "S"}, {"harness", "claude"}, {"fleet", "work"}, {"state", "needs_you"}, {"reason", "stop"}}}); err != nil {
		t.Fatal(err)
	}
	log, release := heldLog(t, r.home)
	failing := &atomic.Value{}
	failing.Store("")
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work"}}}
	svc := &ships.Service{State: r.store, Host: brittleHost{host, failing}, Hub: server.NewHub(), Outcomes: log,
		Launcher: &launcher.Launcher{Home: r.home, Config: func() *config.Config { return cfg }}}
	f.svc.Ships = svc
	mux := http.NewServeMux()
	svc.Routes(mux)
	f.ship("s", f.path("zz"))
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, "Start."))
	return &sendingShip{f: f, mux: mux, release: release, log: log, failing: failing}
}

// post sends the ship its next prompt as AdmiralBot, or as the engineer.
func (s *sendingShip) post(text string, bot bool) int {
	ctx := context.Background()
	if bot {
		ctx = actor.WithFleet(ctx, "work")
	}
	code, _ := gapPost(ctx, s.mux, "/api/ships/s/next", text)
	return code
}

func gapPost(ctx context.Context, mux *http.ServeMux, path, text string) (int, string) {
	body, _ := json.Marshal(map[string]string{"text": text})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "POST", path, bytes.NewReader(body)))
	return rec.Code, rec.Body.String()
}

// arrives appends the line the harness records for text, stamped now.
func (s *sendingShip) arrives(id, text string) {
	s.f.t.Helper()
	appendTo(s.f.t, s.f.path("zz"), claudeLine("user", id, time.Now().UTC(), text))
}

func TestBotPromptIsMarkedBeforeItsRecordIsWritten(t *testing.T) {
	t.Parallel()
	s := newSendingShip(t)
	t.Cleanup(s.release)
	sub := dial(t, serve(t, s.f))
	sub.send("conversation_open", "s")
	sub.opened("s")

	if code := s.post(botWords, true); code >= 300 {
		t.Fatalf("POST next = %d", code)
	}
	s.arrives("u-1", botWords)
	wantShown(t, "the push before the record", pushedParts(t, sub.next("AdmiralBot's next prompt")), card(botWords))
	wantShown(t, "the page before the record", partGet(t, s.f, "s/conversation"), plain("Start."), card(botWords))
	if files, _ := filepath.Glob(filepath.Join(s.f.svc.Ships.Launcher.Home, "outcomes", "*.jsonl")); len(files) != 0 {
		t.Fatalf("the record was written while the log was held: %v", files)
	}

	s.release()
	s.log.Flush()
	// One send marks one item: the same words typed again by hand stay the engineer's.
	s.arrives("u-2", botWords)
	wantShown(t, "the page once the record is written", partGet(t, s.f, "s/conversation"), plain("Start."), card(botWords), plain(botWords))
}

func TestBotPromptOnALiveCodexShipIsMarkedBeforeItsRecordIsWritten(t *testing.T) {
	t.Parallel()
	s := newSendingShip(t)
	t.Cleanup(s.release)
	fake := newLiveFake(t)
	s.f.liveShip(fake, false)
	s.f.startLive()
	s.f.serving(fake)
	sub := dial(t, serve(t, s.f))
	sub.send("conversation_open", "s")
	sub.opened("s")

	if code := s.post(botWords, true); code >= 300 {
		t.Fatalf("POST next = %d", code)
	}
	fake.push(codexCompleted(liveThread, codexUser("um-next", botWords, time.Now().UTC())))
	wantShown(t, "the push before the record", pushedParts(t, sub.next("AdmiralBot's next prompt")), card(botWords))
	if files, _ := filepath.Glob(filepath.Join(s.f.svc.Ships.Launcher.Home, "outcomes", "*.jsonl")); len(files) != 0 {
		t.Fatalf("the record was written while the log was held: %v", files)
	}
}

func TestBotPromptThatWasNeverTypedMarksNothing(t *testing.T) {
	t.Parallel()
	s := newSendingShip(t)
	t.Cleanup(s.release)

	const lost, hers, unsent = "Lost on the way.", "Typed by the engineer.", "Waiting for Enter."
	s.failing.Store("SendText")
	if code := s.post(lost, true); code < 300 {
		t.Fatalf("POST next with typing broken = %d, want a failure", code)
	}
	s.arrives("u-1", lost)
	s.failing.Store("")
	if code := s.post(hers, false); code >= 300 {
		t.Fatalf("the engineer's POST next = %d", code)
	}
	s.arrives("u-2", hers)
	// Text left in the prompt is still sent: whoever presses Enter, the words are AdmiralBot's.
	s.failing.Store("SendKey")
	if code := s.post(unsent, true); code != http.StatusInternalServerError {
		t.Fatalf("POST next with Enter broken = %d, want 500", code)
	}
	s.arrives("u-3", unsent)

	wantShown(t, "the page", partGet(t, s.f, "s/conversation"), plain("Start."), plain(lost), plain(hers), card(unsent))
}

type gapOrders struct{}

func (gapOrders) Order(string, string) (text, title, repo, url, panel string, err *launcher.Error) {
	return "order", "title", "", "", "p", nil
}
func (gapOrders) Stack(string, string) (int, string, bool) { return 0, "", false }
func (gapOrders) StackPRs(string, string) []string         { return nil }
func (gapOrders) Launched(string, string)                  {}

// wakingShip is a moored claude ship "saltpaw" in a real ships service over a real tmux server.
type wakingShip struct {
	f        *fixture
	svc      *ships.Service
	mux      *http.ServeMux
	home     string
	pipe     *os.File // the fake claude writes its prompt here, ended by a NUL
	log      *outcomes.Writer
	released func()
}

func newWakingShip(t *testing.T) *wakingShip {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	f := newFixture(t)
	tmp := tmuxtest.Dir(t, "bw")
	sock := filepath.Join(tmp, "tmux.sock")
	// The fake claude hands over its prompt through a pipe, so the read below is the signal that it started.
	pipe := filepath.Join(tmp, "prompt")
	if out, err := exec.Command("mkfifo", pipe).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v: %s", err, out)
	}
	// Held read-write: macOS can leave a reader asleep in open after a writer has come and gone.
	prompts, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = prompts.Close() })
	exe := filepath.Join(tmp, "claude")
	testexe.Write(t, exe, "#!/bin/sh\nfor last; do :; done\nprintf '%s\\0' \"$last\" > '"+pipe+"'\nexec sleep 600\n")

	root, home := t.TempDir(), t.TempDir()
	checkout := filepath.Join(root, "widgets")
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{root},
		Harnesses: []config.Harness{{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}}}}}}
	if err := moor.Write(home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
		Skill: moor.Skill{Kind: "skill", Name: "review"}, Checkout: checkout, Resume: resume, MooredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	host, _ := sessionhost.StartAt(tmux, sock)
	tmuxtest.Go(t, host.Run)
	select {
	case <-host.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	log, release := heldLog(t, home)
	svc := &ships.Service{State: st, Host: host, Hub: server.NewHub(), Outcomes: log, Orders: gapOrders{},
		RiskAccepted: func(string, string) (string, bool, error) { return "darwin", true, nil },
		Reserve:      func([]string) (func(), string, string) { return func() {}, "", "" },
		Launcher:     &launcher.Launcher{Home: home, Tmux: tmux, Socket: sock, Ops: sessionhost.OpenAt(tmux, sock), Config: func() *config.Config { return cfg }}}
	f.svc.Ships = svc
	mux := http.NewServeMux()
	svc.Routes(mux)
	return &wakingShip{f: f, svc: svc, mux: mux, home: home, pipe: prompts, log: log, released: release}
}

// prompt waits for the fake claude to start and returns the prompt it got.
func (w *wakingShip) prompt(t *testing.T) string {
	t.Helper()
	s, err := bufio.NewReader(w.pipe).ReadString(0)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(s, "\x00")
}

func TestBotWakeTextIsMarkedBeforeItsRecordIsWritten(t *testing.T) {
	t.Parallel()
	w := newWakingShip(t)
	f, mux, log, release := w.f, w.mux, w.log, w.released

	if code, why := gapPost(actor.WithFleet(context.Background(), "work"), mux, "/api/ships/saltpaw/wake", botWords); code >= 300 {
		t.Fatalf("POST wake = %d %s", code, why)
	}
	prompt := w.prompt(t)
	before := resume + " "
	if !strings.HasPrefix(prompt, before+botWords) {
		t.Fatalf("the wake's first prompt = %q, want it to open %q", prompt, before+botWords)
	}
	f.ship("saltpaw", f.path("zz"))
	appendTo(t, f.path("zz"), commandLine("u-1", time.Now().UTC(), prompt))

	// The harness records the prompt without its final newline.
	want := woke(strings.TrimSpace(prompt), resume, botWords, strings.TrimSpace(strings.TrimPrefix(prompt, before+botWords)))
	wantShown(t, "the page before the record", partGet(t, f, "saltpaw/conversation"), want)
	release()
	log.Flush()
	wantShown(t, "the page once the record is written", partGet(t, f, "saltpaw/conversation"), want)
}

func TestBotWakeTextIsPushedMarkedBeforeItsRecordIsWritten(t *testing.T) {
	t.Parallel()
	w := newWakingShip(t)
	f := w.f
	t.Cleanup(w.released)

	if code, why := gapPost(actor.WithFleet(context.Background(), "work"), w.mux, "/api/ships/saltpaw/wake", botWords); code >= 300 {
		t.Fatalf("POST wake = %d %s", code, why)
	}
	prompt := w.prompt(t)
	f.ship("saltpaw", f.path("zz"))
	appendTo(t, f.path("zz"), claudeLine("assistant", "a-0", time.Now().UTC(), "Waking."))
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "saltpaw")
	sub.opened("saltpaw")
	appendTo(t, f.path("zz"), commandLine("u-1", time.Now().UTC(), prompt))

	after := strings.TrimSpace(strings.TrimPrefix(prompt, resume+" "+botWords))
	wantShown(t, "the wake's push", pushedParts(t, sub.next("the wake")), woke(strings.TrimSpace(prompt), resume, botWords, after))
}

// noStart is a tmux that refuses every new session, so a launch fails after its prompt is built.
type noStart struct{ sessionhost.Ops }

func (noStart) StartSession(context.Context, sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	return "", errors.New("no new session")
}

func TestBotWakeThatFailedToLaunchMarksNothing(t *testing.T) {
	t.Parallel()
	w := newWakingShip(t)
	w.released()
	w.svc.Launcher.Ops = noStart{w.svc.Launcher.Ops}

	code, why := gapPost(actor.WithFleet(context.Background(), "work"), w.mux, "/api/ships/saltpaw/wake", botWords)
	if code < 300 || !strings.Contains(why, "no new session") {
		t.Fatalf("POST wake = %d %s, want the launch to fail", code, why)
	}
	// The control is a send that did happen, so a server that marks nothing fails too.
	const control = "Control: push when green."
	(&botRig{f: w.f, home: w.home}).nextSent("saltpaw", control, botDay)
	prompt := resume + " " + botWords
	w.f.ship("saltpaw", w.f.path("zz"))
	appendTo(t, w.f.path("zz"), claudeLine("user", "u-0", botDay.Add(time.Second), control)+
		commandLine("u-1", time.Now().UTC(), prompt))

	wantShown(t, "the page", partGet(t, w.f, "saltpaw/conversation"), card(control), plain(prompt))
}
