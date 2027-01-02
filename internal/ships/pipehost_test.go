// The ship list against a session host's pipe, which comes and goes under it.
package ships

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/testexe"
)

type pipeShips struct {
	s     *Service
	pipe  *hosttest.Host
	host  sessionhost.SessionHost
	ticks chan time.Time
	work  string
}

func newPipeShips(t *testing.T) *pipeShips {
	t.Helper()
	return newPipeShipsOn(t, hosttest.New(t))
}

// newPipeShipsOn is for a pipe that holds something before the server first looks at it.
func newPipeShipsOn(t *testing.T, pipe *hosttest.Host) *pipeShips {
	t.Helper()
	home, work := t.TempDir(), t.TempDir()
	env := claudeEnv(t)
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "claude", Executable: testexe.Idle(t), Found: true, Env: env}}}}}
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &pipeShips{pipe: pipe, ticks: make(chan time.Time), work: work}
	p.host = p.pipe.Server(t)
	p.s = &Service{Host: p.host, State: st, Hub: server.NewHub(), Outcomes: newOutcomes(t, home), ticks: p.ticks,
		Launcher: &launcher.Launcher{Home: home, Pipe: true, Socket: pipeproto.Socket, Ops: p.host, Fleets: p.host,
			Config: func() *config.Config { return cfg }}}
	t.Cleanup(p.s.settleWG.Wait)
	return p
}

// run follows the host until the test ends.
func (p *pipeShips) run(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	ctx := t.Context()
	go func() {
		defer close(done)
		p.s.Run(ctx)
	}()
	t.Cleanup(func() { <-done })
	<-p.s.Started()
}

// pass returns once a whole pass has run after the call.
func (p *pipeShips) pass() {
	p.ticks <- time.Now()
	p.ticks <- time.Now()
}

const pipeLaunched = "2026-01-01T00:00:00Z"

// record writes the launch record of a ship that can be resumed, conversation file and all.
func (p *pipeShips) record(t *testing.T, name, conversation string, lostAt time.Time) {
	t.Helper()
	env := p.s.Launcher.Config().Fleets[0].Harnesses[0].Env
	for _, path := range []string{
		launcher.ConversationPath("claude", env["CLAUDE_CONFIG_DIR"], p.work, conversation),
		launcher.ResumePath("claude", env["CLAUDE_CONFIG_DIR"], p.work, conversation),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moor.WriteLaunch(p.s.Launcher.Home, moor.LaunchRecord{Record: moor.Record{Name: name, Session: name, Fleet: "work", Harness: "claude",
		Skill: moor.Skill{Kind: "none"}, Checkout: p.work, Launched: pipeLaunched},
		Dir: p.work, Socket: pipeproto.Socket, Conversation: conversation, LostAt: lostAt}); err != nil {
		t.Fatal(err)
	}
}

// start runs the ship's session on the host, starting one if none is running.
func (p *pipeShips) start(t *testing.T, name string) {
	t.Helper()
	if err := p.host.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.host.StartSession(t.Context(), sessionhost.SessionSpec{Name: name, Dir: p.work, Anchor: true,
		Argv:    []string{conformance.PaneBot(t), filepath.Join(t.TempDir(), "gate")},
		Env:     map[string]string{"PATH": os.Getenv("PATH")},
		Options: [][2]string{{"name", name}, {"fleet", "work"}, {"harness", "claude"}, {"dir", p.work}, {"launched", pipeLaunched}}}); err != nil {
		t.Fatal(err)
	}
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// exit ends the host and returns once the server has found none there.
func (p *pipeShips) exit(t *testing.T) {
	t.Helper()
	p.reread(t, p.pipe.Exit)
}

// reread runs drop, which costs the server its connection, and returns once the host is known again.
func (p *pipeShips) reread(t *testing.T, drop func()) {
	t.Helper()
	events, cancel := p.host.Subscribe()
	defer cancel()
	drop()
	for ev := range events {
		if ev.Kind == sessionhost.Resumed {
			return
		}
	}
}

func (p *pipeShips) lost(t *testing.T, name string) (lostAt time.Time, ended int) {
	t.Helper()
	r, ok, err := moor.ReadLaunch(p.s.Launcher.Home, name)
	if err != nil || !ok {
		t.Fatalf("record of %s: %v, %v", name, ok, err)
	}
	return r.LostAt, len(outcomeLines(t, p.s.Launcher.Home, name, "ended"))
}

const firstConversation, secondConversation = "0f8fad5b-d9cb-469f-a165-70867728950e", "7c9e6679-7425-40de-944b-e07fc1f90ae7"

func TestEveryWayAHostGoesLeavesItsShipsLostAndResumable(t *testing.T) {
	t.Parallel()
	for name, goes := range map[string]func(*testing.T, *pipeShips){
		"it crashes with the server up": func(t *testing.T, p *pipeShips) {
			p.start(t, "alpha")
			p.start(t, "beta")
			p.run(t)
			p.pass()
			if at, _ := p.lost(t, "alpha"); !at.IsZero() {
				t.Fatal("lost while its host runs")
			}
			p.exit(t)
		},
		"it went while the server was down": func(t *testing.T, p *pipeShips) { p.run(t) },
		"a new one replaced it before the server looked": func(t *testing.T, p *pipeShips) {
			conn, err := p.pipe.Start(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()
			p.run(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPipeShips(t)
			p.record(t, "alpha", firstConversation, time.Time{})
			p.record(t, "beta", secondConversation, time.Time{})
			goes(t, p)
			p.pass()
			p.pass()
			for _, ship := range []string{"alpha", "beta"} {
				if at, ended := p.lost(t, ship); at.IsZero() || ended != 1 {
					t.Fatalf("%s: lost at %v with %d ended lines, want lost with one", ship, at, ended)
				}
			}
			one, lerr := p.s.Resume(t.Context(), "alpha")
			if lerr != nil || one.Session != "alpha" {
				t.Fatalf("Resume = %+v, %v", one, lerr)
			}
			rest, lerr := p.s.ResumeAll(t.Context())
			if lerr != nil || len(rest) != 1 || rest[0].Session != "beta" || rest[0].Error != "" {
				t.Fatalf("ResumeAll = %+v, %v", rest, lerr)
			}
		})
	}
}

// answers is a host's answer to whether it has a session.
type answers struct {
	sessionhost.Ops
	has bool
	err error
}

func (a answers) HasSession(context.Context, string) (bool, error) { return a.has, a.err }

func TestOnlyAHostThatSaysItHasNoSessionMakesAShipLost(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer answers
		lost   bool
	}{
		"it says it has none":       {answers{}, true},
		"it has it":                 {answers{has: true}, false},
		"the pipe is busy":          {answers{err: sessionhost.ErrHostUnavailable}, false},
		"it does not answer":        {answers{err: sessionhost.ErrNoAnswer}, false},
		"the pipe is another's":     {answers{err: sessionhost.ErrNotOurHost}, false},
		"it is outdated":            {answers{err: sessionhost.ErrHostOutdated}, false},
		"the connection is dropped": {answers{err: io.ErrUnexpectedEOF}, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPipeShips(t)
			p.record(t, "alpha", firstConversation, time.Time{})
			if err := p.host.AwaitRead(t.Context(), "work"); err != nil {
				t.Fatal(err)
			}
			p.s.Launcher.Ops = c.answer
			p.s.detectLost(t.Context(), map[string]bool{})
			if at, _ := p.lost(t, "alpha"); at.IsZero() == c.lost {
				t.Errorf("lost at %v, want lost %v", at, c.lost)
			}
		})
	}
}

func TestAShipUnderwayAtARebootIsListedLostAndResumes(t *testing.T) {
	p := newPipeShips(t)
	p.record(t, "alpha", firstConversation, time.Time{})
	p.s.amendLaunch("alpha", func(r *moor.LaunchRecord) { r.Status = StatusUnderway })
	mux := http.NewServeMux()
	p.s.Routes(mux)
	p.run(t)

	list := httptest.NewRecorder()
	mux.ServeHTTP(list, httptest.NewRequest("GET", "/api/ships", nil))
	var got struct{ Ships []Ship }
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET /api/ships = %s: %v", list.Body, err)
	}
	if ships := got.Ships; len(ships) != 1 || ships[0].Session != "alpha" || ships[0].Status != "lost" || ships[0].Recover != "resume" {
		t.Fatalf("ships = %+v, want alpha lost, offering Resume", ships)
	}
	resumed := httptest.NewRecorder()
	mux.ServeHTTP(resumed, httptest.NewRequest("POST", "/api/ships/alpha/resume", nil))
	if resumed.Code != http.StatusCreated || p.pipe.Starts() != 1 {
		t.Errorf("resume = %d %s with %d hosts started, want it back on a new host", resumed.Code, resumed.Body, p.pipe.Starts())
	}
}

// gated holds a session's start until the test lets it go.
type heldStart struct {
	sessionhost.Ops
	at, release chan struct{}
}

func (g heldStart) StartSession(ctx context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	g.at <- struct{}{}
	<-g.release
	return g.Ops.StartSession(ctx, spec)
}

// startedThenHeld makes the session and holds the start before the server hears of it.
type startedThenHeld struct {
	sessionhost.Ops
	at, release chan struct{}
}

func (g startedThenHeld) StartSession(ctx context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	pane, err := g.Ops.StartSession(ctx, spec)
	g.at <- struct{}{}
	<-g.release
	return pane, err
}

func TestAHostLostDuringAResumeDoesNotLoseThatShipAgain(t *testing.T) {
	p := newPipeShips(t)
	lostAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	p.record(t, "alpha", firstConversation, lostAt)
	gate := heldStart{p.host, make(chan struct{}), make(chan struct{})}
	p.s.Launcher.Ops = gate
	p.run(t)
	refused := make(chan *launcher.Error, 1)
	go func() {
		_, lerr := p.s.Resume(t.Context(), "alpha")
		refused <- lerr
	}()
	<-gate.at
	// The replacement host is up and empty, and then it goes too.
	p.pass()
	p.exit(t)
	p.pass()
	gate.release <- struct{}{}
	if lerr := <-refused; lerr == nil {
		t.Fatal("Resume succeeded with its host gone")
	}
	p.pass()
	if at, ended := p.lost(t, "alpha"); !at.Equal(lostAt) || ended != 1 {
		t.Errorf("lost at %v with %d ended lines, want the one loss", at, ended)
	}
}

// endedLines is how many `ended` lines the log holds, of any ship.
func endedLines(t *testing.T, home string) (n int) {
	t.Helper()
	outcomeLines(t, home, "", "ended") // flushes the log
	files, err := filepath.Glob(filepath.Join(home, "outcomes", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		n += strings.Count(string(b), `"event":"ended"`)
	}
	return n
}

func TestAHostLostDuringALaunchDoesNotLoseThatShipEarly(t *testing.T) {
	p := newPipeShips(t)
	gate := startedThenHeld{p.host, make(chan struct{}), make(chan struct{})}
	p.s.Launcher.Ops = gate
	p.run(t)
	done := make(chan *launcher.Error, 1)
	go func() {
		_, lerr := p.s.Launch(t.Context(), launcher.Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: launcher.Skill{Kind: "none"}})
		done <- lerr
	}()
	<-gate.at
	// The session is live and has no record yet: a pass must not make one from it.
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.pass()
	if records := p.s.launchRecords(); len(records) != 0 {
		t.Errorf("records during the launch = %+v, want none until it ends", records)
	}
	p.exit(t)
	p.pass()
	if records, n := p.s.launchRecords(), endedLines(t, p.s.Launcher.Home); len(records) != 0 || n != 0 {
		t.Errorf("with its host gone mid-launch: records %+v and %d ended lines, want neither", records, n)
	}
	gate.release <- struct{}{}
	if lerr := <-done; lerr != nil {
		t.Fatalf("Launch of a session the host made: %v", lerr)
	}
}

func TestResumeWithNoHostRunningStartsOne(t *testing.T) {
	p := newPipeShips(t)
	const conversation = "0f8fad5b-d9cb-469f-a165-70867728950e"
	env := p.s.Launcher.Config().Fleets[0].Harnesses[0].Env
	for _, path := range []string{
		launcher.ConversationPath("claude", env["CLAUDE_CONFIG_DIR"], p.work, conversation),
		launcher.ResumePath("claude", env["CLAUDE_CONFIG_DIR"], p.work, conversation),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moor.WriteLaunch(p.s.Launcher.Home, moor.LaunchRecord{Record: moor.Record{Name: "alpha", Session: "alpha", Fleet: "work", Harness: "claude",
		Skill: moor.Skill{Kind: "none"}, Checkout: p.work, Launched: "2026-01-01T00:00:00Z"},
		Dir: p.work, Socket: pipeproto.Socket, Conversation: conversation, LostAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	p.run(t)
	got, lerr := p.s.Resume(t.Context(), "alpha")
	if lerr != nil {
		t.Fatalf("Resume = %v", lerr)
	}
	if got.Session != "alpha" || p.pipe.Starts() != 1 {
		t.Errorf("ship %q, %d hosts started", got.Session, p.pipe.Starts())
	}
}

func TestAResumedShipOfASessionHostIsNotToldOfTmux(t *testing.T) {
	p := newPipeShips(t)
	note := p.s.resumeRequest(moor.LaunchRecord{Record: moor.Record{Name: "alpha", Harness: "claude", Skill: moor.Skill{Kind: "none"}}}).Prompt
	if !strings.Contains(note, "session host stopped") || strings.Contains(note, "tmux") {
		t.Errorf("resume note = %q", note)
	}
}
