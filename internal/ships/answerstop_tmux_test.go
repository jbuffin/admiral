package ships

// Answering one stop of a pane under its lock, replayed on a real tmux pane that records every byte it is sent.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func (p *answerPane) option(name string) string {
	p.t.Helper()
	out, err := exec.Command(p.tmux, "-S", p.sock, "show-options", "-p", "-v", "-t", p.pane, "@admiral-"+name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// stopID is the id the pane's last needs-you write left, and fails the test when it left none.
func (p *answerPane) stopID() string {
	p.t.Helper()
	id := p.option(sessionhost.OptStopID)
	if id == "" {
		p.t.Error("the needs-you write left no @admiral-stop-id on the pane, so no answer can be bound to the stop")
	}
	return id
}

// working is what a hook writes when the ship takes its turn again.
func (p *answerPane) working() {
	p.t.Helper()
	if err := p.s.setPaneState(context.Background(), p.hostPane(), "working", ""); err != nil {
		p.t.Fatal(err)
	}
	if err := p.s.Host.Sync(context.Background()); err != nil {
		p.t.Fatal(err)
	}
}

// read is everything the pane has read so far, without waiting.
func (p *answerPane) read() string {
	b, _ := os.ReadFile(p.stdin)
	return string(b)
}

// sentWith waits for the pane to have read text and returns everything it read.
func (p *answerPane) sentWith(text string) string {
	p.t.Helper()
	waitUntil(p.t, "the pane to read "+text, func() bool { return strings.Contains(p.read(), text) })
	return p.read()
}

// holdSent fails when the pane reads anything but want at any point in the window.
func (p *answerPane) holdSent(want string) {
	p.t.Helper()
	holdsFor(p.t, time.Second, "the pane read "+strings.TrimPrefix(p.read(), want)+" it was not to", func() bool { return p.read() == want })
}

func (p *answerPane) answerStop(ctx context.Context, a StopAnswer) error {
	return p.s.AnswerStop(ctx, "alpha", a)
}

func TestAnswerStopSendsTheKeysOfAPermissionPromptThatIsStillThePanesStop(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("notification:permission_prompt")
	id := p.stopID()
	if err := p.answerStop(context.Background(), StopAnswer{StopID: id, Reason: "notification:permission_prompt", Choice: "allow"}); err != nil {
		t.Fatalf("AnswerStop allow = %v, want nil", err)
	}
	if got := p.sent("1"); got != "1" {
		t.Errorf("Allow sent %q, want %q", got, "1")
	}

	p.needsYou("notification:permission_prompt")
	id2 := p.stopID()
	if id2 == id {
		t.Errorf("a second identical prompt has stop id %q, the first one's: two prompts must differ", id2)
	}
	if err := p.answerStop(context.Background(), StopAnswer{StopID: id2, Reason: "notification:permission_prompt", Choice: "deny"}); err != nil {
		t.Fatalf("AnswerStop deny = %v, want nil", err)
	}
	if got := p.sent("1\x1b"); got != "1\x1b" {
		t.Errorf("Deny sent %q after Allow's, want one more Esc", got)
	}
	if got := p.reason(); got != "stop" {
		t.Errorf("the pane's reason after Deny = %q, want stop", got)
	}
	if id3 := p.option(sessionhost.OptStopID); id3 == "" || id3 == id2 {
		t.Errorf("stop id after Deny = %q, want a new one: the pane now waits on a finished turn", id3)
	}
}

func TestAnswerStopRefusesAndSendsNothingWhenThePaneIsNoLongerAtThatStop(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("notification:permission_prompt")
	old := p.stopID()
	p.needsYou("notification:permission_prompt") // an identical prompt follows the first
	cur := p.stopID()
	ask := StopAnswer{Reason: "notification:permission_prompt", Choice: "allow"}

	for name, a := range map[string]StopAnswer{
		"an earlier identical prompt": {StopID: old, Reason: ask.Reason, Choice: "allow"},
		"another reason":              {StopID: cur, Reason: "permission:Edit", Choice: "allow"},
		"an unknown stop id":          {StopID: "never-minted", Reason: ask.Reason, Choice: "allow"},
	} {
		if err := p.answerStop(context.Background(), a); !errors.Is(err, ErrStopMoved) {
			t.Errorf("AnswerStop for %s = %v, want ErrStopMoved", name, err)
		}
	}
	p.working()
	if err := p.answerStop(context.Background(), StopAnswer{StopID: cur, Reason: ask.Reason, Choice: "allow"}); !errors.Is(err, ErrStopMoved) {
		t.Errorf("AnswerStop for a prompt the ship has left = %v, want ErrStopMoved", err)
	}
	p.holdSent("")
}

func TestAnswerStopForAShipTheHostDoesNotListIsNotFound(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	if err := p.s.AnswerStop(context.Background(), "nobody", StopAnswer{StopID: "x", Reason: "stop", Text: "hi"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AnswerStop for an unknown ship = %v, want ErrNotFound", err)
	}
}

func TestAnswerStopTypesTheTextOfAFinishedTurnAndTheStopIsGone(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	p.needsYou("stop")
	id := p.stopID()
	if err := p.answerStop(context.Background(), StopAnswer{StopID: id, Reason: "stop", Text: "now run the tests"}); err != nil {
		t.Fatalf("AnswerStop text = %v, want nil", err)
	}
	// Enter goes as its own call after the text, so the snapshot waits for it too.
	before := p.sentWith("now run the tests\r")
	err := p.answerStop(context.Background(), StopAnswer{StopID: "stale", Reason: "stop", Text: "second"})
	if !errors.Is(err, ErrStopMoved) {
		t.Errorf("AnswerStop with another stop id = %v, want ErrStopMoved", err)
	}
	p.holdSent(before)
}

func TestAnswerStopRefusesAnAnswerTheStopCannotTakeAndSendsNothing(t *testing.T) {
	t.Parallel()
	menu := map[string]StopAnswer{
		"ExitPlanMode":      {Reason: "permission:ExitPlanMode", Choice: "allow"},
		"AskUserQuestion":   {Reason: "permission:AskUserQuestion", Choice: "deny"},
		"an unknown choice": {Reason: "permission:Bash", Choice: "maybe"},
		"text on a prompt":  {Reason: "permission:Bash", Text: "hi"},
	}
	for name, a := range menu {
		t.Run(name, func(t *testing.T) {
			p := newAnswerPane(t, "claude", nil)
			p.needsYou(a.Reason)
			a.StopID = p.stopID()
			var refused *StopRefused
			if err := p.answerStop(context.Background(), a); !errors.As(err, &refused) {
				t.Errorf("AnswerStop = %v, want a *StopRefused naming why", err)
			}
			p.holdSent("")
		})
	}
	t.Run("text a pane cannot be typed", func(t *testing.T) {
		p := newAnswerPane(t, "claude", nil)
		p.needsYou("stop")
		var refused *StopRefused
		for name, text := range map[string]string{"empty": " ", "a control byte": "a\x1bb", "a choice on a stop": ""} {
			a := StopAnswer{StopID: p.stopID(), Reason: "stop", Text: text}
			if name == "a choice on a stop" {
				a.Choice = "allow"
			}
			if err := p.answerStop(context.Background(), a); !errors.As(err, &refused) {
				t.Errorf("AnswerStop with %s = %v, want a *StopRefused", name, err)
			}
		}
		p.holdSent("")
	})
}

// copilotBoxCommand stands in for Copilot's message box: it draws what it has read since the last Enter in the box,
// keeps what was sent above it, and logs every byte to the file it is given.
func copilotBoxCommand(log string) string {
	return `stty raw -echo; exec perl -e '$|=1; open(L,">>",$ARGV[0]); my $r="─"x40; my($t,$sent)=("","");
		sub draw { print "\e[2J\e[H$sent$r\r\n❯ ", join("\r\n  ", $t =~ /.{1,70}/g), "\r\n$r\r\n / commands" }
		print "\e[?1049h"; draw(); while (sysread(STDIN,$b,4096)) { syswrite(L,$b); $b =~ s/\e\[20[01]~//g;
		for (split /(\r)/, $b) { if ($_ eq "\r") { $sent .= "$t\r\n"; $t="" } else { $t .= $_ } } draw() }' ` + log
}

// newCopilotBoxPane is newAnswerPane for a Copilot ship that is sent messages.
func newCopilotBoxPane(t *testing.T) *answerPane {
	t.Helper()
	return newPaneRunning(t, "copilot", nil, copilotBoxCommand)
}

func TestAnAnswerThroughAnyShipsRouteMarksTheStopAnsweredByTheEngineer(t *testing.T) {
	t.Parallel()
	routes := map[string]struct{ reason, path, body string }{
		"answer":    {"notification:permission_prompt", "/answer", `{"card":"permission","reason":"notification:permission_prompt","choice":"allow"}`},
		"messages":  {"stop", "/messages", `{"text":"hello"}`},
		"next":      {"stop", "/next", `{"text":"hello"}`},
		"interrupt": {"stop", "/interrupt", ``},
	}
	for name, rt := range routes {
		t.Run(name, func(t *testing.T) {
			p := newCopilotBoxPane(t)
			p.needsYou(rt.reason)
			id := p.stopID()
			rec := httptest.NewRecorder()
			p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha"+rt.path, strings.NewReader(rt.body)))
			if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
				t.Fatalf("POST %s = %d %s, want it to succeed", rt.path, rec.Code, rec.Body)
			}
			if got := p.option(sessionhost.OptStopAnswered); got != id {
				t.Errorf("@admiral-stop-answered = %q, want %q: the stop id alone, for the engineer", got, id)
			}
		})
	}
}

func TestAnAnswerUnderTheAdmiralBotTokenMarksTheStopAnsweredViaAdmiralBot(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("notification:permission_prompt")
	id := p.stopID()
	ctx := actor.WithFleet(context.Background(), "work")
	if err := p.answerStop(ctx, StopAnswer{StopID: id, Reason: "notification:permission_prompt", Choice: "allow"}); err != nil {
		t.Fatalf("AnswerStop = %v, want nil", err)
	}
	if got, want := p.option(sessionhost.OptStopAnswered), id+" admiralbot"; got != want {
		t.Errorf("@admiral-stop-answered = %q, want %q", got, want)
	}
}

func TestAnAnswerARouteRefusesMarksNoStopAnswered(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("notification:permission_prompt")
	code, _ := p.post(`{"card":"permission","reason":"permission:Edit","choice":"allow"}`)
	if code != http.StatusConflict {
		t.Fatalf("POST answer for another reason = %d, want 409", code)
	}
	if got := p.option(sessionhost.OptStopAnswered); got != "" {
		t.Errorf("@admiral-stop-answered = %q after a refused answer, want none", got)
	}
}

func TestAnswerStopAnswersAStopOnceWhicheverRouteGotThereFirst(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	p.needsYou("stop")
	id := p.stopID()
	if err := p.answerStop(context.Background(), StopAnswer{StopID: id, Reason: "stop", Text: "first"}); err != nil {
		t.Fatalf("AnswerStop = %v, want nil", err)
	}
	sent := p.sentWith("first\r")
	if err := p.answerStop(context.Background(), StopAnswer{StopID: id, Reason: "stop", Text: "second"}); !errors.Is(err, ErrStopMoved) {
		t.Errorf("a second answer to the same stop = %v, want ErrStopMoved", err)
	}
	p.holdSent(sent)
}

func TestAStopIdTheHostCouldNotHaveMintedIsNoStopId(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	p.needsYou("stop")
	forged := "t-1"
	if out, err := exec.Command(p.tmux, "-S", p.sock, "set-option", "-p", "-t", p.pane, "@admiral-stop-id", forged).CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v %s", err, out)
	}
	if err := p.answerStop(context.Background(), StopAnswer{StopID: forged, Reason: "stop", Text: "hi"}); !errors.Is(err, ErrStopMoved) {
		t.Errorf("AnswerStop at a pane whose stop id is %q = %v, want ErrStopMoved", forged, err)
	}
	p.holdSent("")
}

func TestAShipListsOnlyAStopIdAndAnAnsweredMarkTheHostCouldHaveMinted(t *testing.T) {
	t.Parallel()
	id := sessionhost.NewStopID()
	opts := func(stop, answered string) map[string]string {
		return map[string]string{"harness": "claude", sessionhost.OptStopID: stop, sessionhost.OptStopAnswered: answered}
	}
	good := FromSession(sessionhost.Session{Name: "a", PaneID: "%1", State: "needs_you", Reason: "stop", Options: opts(id, id+" admiralbot")}, time.Now())
	if good.StopID != id || good.StopAnswered == nil || good.StopAnswered.StopID != id || good.StopAnswered.Via != "admiralbot" {
		t.Errorf("a minted id lists as %q and %+v, want it and its mark", good.StopID, good.StopAnswered)
	}
	for name, o := range map[string]map[string]string{
		"a forged stop id":      opts("t-1", ""),
		"a forged answered id":  opts(id, "t-1"),
		"a forged answered via": opts(id, id+" nobody"),
	} {
		sh := FromSession(sessionhost.Session{Name: "a", PaneID: "%1", State: "needs_you", Reason: "stop", Options: o}, time.Now())
		if name == "a forged stop id" && sh.StopID != "" || name != "a forged stop id" && sh.StopAnswered != nil {
			t.Errorf("%s lists as %q and %+v, want none", name, sh.StopID, sh.StopAnswered)
		}
	}
}

func (p *answerPane) next(body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/next", strings.NewReader(body)))
	return rec
}

const stopMovedSays = `"error":"ship alpha no longer waits on that stop"`

func TestNextNamingAStopTheShipNoLongerWaitsOnTypesNothing(t *testing.T) {
	t.Parallel()
	for name, move := range map[string]func(p *answerPane) (stale string){
		"an earlier finished turn": func(p *answerPane) string {
			p.needsYou("stop")
			old := p.stopID()
			p.needsYou("stop")
			return old
		},
		"an unknown stop id": func(p *answerPane) string {
			p.needsYou("stop")
			return "never-minted"
		},
		"a turn the ship has left": func(p *answerPane) string {
			p.needsYou("stop")
			id := p.stopID()
			p.working()
			return id
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newAnswerPane(t, "claude", nil)
			rec := p.next(`{"text":"too late","stop_id":"` + move(p) + `"}`)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), stopMovedSays) {
				t.Errorf("next = %d %s, want 409 %s", rec.Code, rec.Body, stopMovedSays)
			}
			p.holdSent("")
		})
	}
}

func TestNextNamingTheShipsStopTypesOnceAndASecondOneIsRefused(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	p.needsYou("stop")
	id := p.stopID()
	if rec := p.next(`{"text":"first","stop_id":"` + id + `"}`); rec.Code != http.StatusOK {
		t.Fatalf("next = %d %s, want 200", rec.Code, rec.Body)
	}
	sent := p.sentWith("first\r")
	if got := p.option(sessionhost.OptStopAnswered); got != id {
		t.Errorf("@admiral-stop-answered = %q, want %q", got, id)
	}
	rec := p.next(`{"text":"second","stop_id":"` + id + `"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), stopMovedSays) {
		t.Errorf("a second next for that stop = %d %s, want 409 %s", rec.Code, rec.Body, stopMovedSays)
	}
	p.holdSent(sent)
}

func TestAdmiralBotsNextNamingAStopKeepsWhatItsNextDoes(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	home := p.s.Launcher.Home
	p.s.Outcomes = newOutcomes(t, home)
	p.needsYou("stop")
	id := p.stopID()
	next := func(text string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/ships/alpha/next", strings.NewReader(`{"text":"`+text+`","stop_id":"`+id+`"}`))
		p.mux.ServeHTTP(rec, req.WithContext(actor.WithFleet(req.Context(), "work")))
		return rec
	}
	if rec := next("!rm -rf x"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "never a harness command") {
		t.Errorf("a shell line = %d %s, want 400 never a harness command", rec.Code, rec.Body)
	}
	p.holdSent("")
	if rec := next("carry on"); rec.Code != http.StatusOK {
		t.Fatalf("next = %d %s, want 200", rec.Code, rec.Body)
	}
	p.sentWith("carry on\r")
	records := outcomeLines(t, home, "alpha", "resumed")
	if len(records) != 1 || records[0]["via"] != actor.Via || records[0]["sent"] == nil {
		t.Errorf("resumed records = %v, want one via AdmiralBot that says where its words are", records)
	}
	if held := p.s.PendingBotSends("alpha"); len(held) != 0 {
		t.Errorf("held sends once the record is written = %v, want none", held)
	}
}
