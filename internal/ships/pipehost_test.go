// The ship list against a session host's pipe, which comes and goes under it.
package ships

import (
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
	home, work := t.TempDir(), t.TempDir()
	env := claudeEnv(t)
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "claude", Executable: testexe.Program(), Found: true, Env: env}}}}}
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &pipeShips{pipe: hosttest.New(t), ticks: make(chan time.Time), work: work}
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

func TestAShipOfAHostThatExitedIsNeitherEndedNorLost(t *testing.T) {
	p := newPipeShips(t)
	if err := p.host.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), "gate")
	if _, err := p.host.StartSession(t.Context(), sessionhost.SessionSpec{Name: "alpha", Dir: p.work, Anchor: true,
		Argv:    []string{conformance.PaneBot(t), gate},
		Env:     map[string]string{"PATH": os.Getenv("PATH")},
		Options: [][2]string{{"name", "alpha"}, {"fleet", "work"}, {"harness", "claude"}, {"dir", p.work}, {"launched", "2026-01-01T00:00:00Z"}}}); err != nil {
		t.Fatal(err)
	}
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.run(t)
	p.pass()
	kept := func(when string) {
		t.Helper()
		r, ok, err := moor.ReadLaunch(p.s.Launcher.Home, "alpha")
		if err != nil || !ok || r.Socket != pipeproto.Socket || r.Ended || !r.LostAt.IsZero() {
			t.Fatalf("%s: record %+v, %v, %v; want it kept, not ended or lost", when, r, ok, err)
		}
	}
	kept("while it runs")

	events, cancel := p.host.Subscribe()
	defer cancel()
	p.pipe.Exit()
	// Resumed says the server has learned that no host is there.
	for ev := range events {
		if ev.Kind == sessionhost.Resumed {
			break
		}
	}
	p.pass()
	kept("with no host")

	if err := p.host.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	p.pass()
	kept("on a new host")
	p.s.Outcomes.Close()
	if lines := outcomeLines(t, p.s.Launcher.Home, "alpha", "ended"); len(lines) != 0 {
		t.Errorf("outcomes say it ended: %v", lines)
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
