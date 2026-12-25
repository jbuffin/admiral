// A hand over a session host's pipe, when the host is told to stop between the ship's stop and its relaunch.
package ships

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// handOnAClosingHost finishes alpha's hand with the host closing as the relaunch is admitted, and lets the
// host exit once the relaunch has been turned away. prepare changes the entry before it is finished.
func handOnAClosingHost(t *testing.T, prepare func(*handEntry)) *pipeShips {
	t.Helper()
	p := newPipeShips(t)
	p.run(t)
	if _, lerr := p.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: p.work, Session: "alpha", Name: "Alpha",
		Skill: launcher.Skill{Kind: "none"}}); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	p.s.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/alpha/commodore", strings.NewReader(`{"kind":"issue"}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("hand = %d %s", rec.Code, rec.Body)
	}
	v, _ := p.s.hands.Load("alpha")
	e := v.(*handEntry)
	ref := filepath.Join(p.work, "design.md")
	dir, _ := p.s.handDir("alpha")
	if err := errors.Join(os.WriteFile(ref, []byte("design"), 0o600),
		os.WriteFile(filepath.Join(dir, handRefFile), []byte(ref+"\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	record := p.s.launchRecords()[0]
	env := p.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"]
	for _, path := range []string{launcher.ConversationPath("claude", env, p.work, record.Conversation),
		launcher.ResumePath("claude", env, p.work, record.Conversation)} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("{}\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	var sess sessionhost.Session
	for _, s := range p.s.sessions() {
		sess = s
	}

	// The config is read as the relaunch is admitted, the one step between the stop and the start.
	cfg, closed := p.s.Launcher.Config, false
	p.s.Launcher.Config = func() *config.Config {
		if _, listed := p.s.find("alpha"); !listed && !closed {
			closed = true
			p.pipe.Closing()
			statusGone(t, p.host)
		}
		return cfg()
	}
	if prepare != nil {
		prepare(e)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.s.finishHand(sess, e)
	}()
	select {
	case <-p.pipe.Refused():
	case <-done:
		t.Fatal("the hand ended without trying to relaunch on the closing host")
	}
	p.pipe.Exit()
	<-done
	return p
}

// statusGone returns once the server has seen its connection to the host drop.
func statusGone(t *testing.T, h sessionhost.SessionHost) {
	for {
		status, changed, _ := sessionhost.StatusOf(h)
		if status.State != sessionhost.HostOK {
			return
		}
		select {
		case <-changed:
		case <-t.Context().Done():
			t.Error("the server never saw the host go")
			return
		}
	}
}

func TestAHandWhoseHostIsClosingRelaunchesOnceItHasGone(t *testing.T) {
	p := handOnAClosingHost(t, nil)

	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := p.s.find("alpha"); !ok || got.Options["skill-kind"] != "commodore" {
		t.Errorf("alpha = %v %v, want it relaunched as Commodore", ok, got.Options)
	}
}

func TestAHandThatStillCannotRelaunchLeavesTheShipLost(t *testing.T) {
	p := handOnAClosingHost(t, func(e *handEntry) {
		e.req.Before = func(string) error { return errors.New("no room") }
	})

	if lostAt, _ := p.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
	if _, lerr := p.s.Resume(t.Context(), "alpha"); lerr != nil {
		t.Errorf("Resume = %v, want the lost ship back", lerr)
	}
}
