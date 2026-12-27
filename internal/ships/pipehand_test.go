// A hand over a session host's pipe, when the host is told to stop between the ship's stop and its relaunch.
package ships

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// handShips is alpha's ship with its hand ready to finish.
type handShips struct {
	*pipeShips
	// onConfig runs as the config is read, once a test stores it.
	onConfig atomic.Pointer[func()]
}

// readyHand is alpha's hand with its ref written. Nothing follows the host: a pass would take the hand a test
// finishes itself for one Admiral lost track of.
func readyHand(t *testing.T) (*handShips, sessionhost.Session, *handEntry) {
	t.Helper()
	p := &handShips{pipeShips: newPipeShips(t)}
	// Wrapped before the first launch, which can leave a goroutine reading the config.
	cfg := p.s.Launcher.Config
	p.s.Launcher.Config = func() *config.Config {
		if f := p.onConfig.Load(); f != nil {
			(*f)()
		}
		return cfg()
	}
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
	return p, sess, e
}

// handOnAClosingHost finishes alpha's hand with the host closing as the relaunch is admitted, and returns once
// the relaunch has been turned away, with the hand still waiting. prepare changes things before it is finished.
func handOnAClosingHost(t *testing.T, prepare func(*handShips, *handEntry)) (p *handShips, done chan struct{}) {
	t.Helper()
	p, sess, e := readyHand(t)

	if prepare != nil {
		prepare(p, e)
	}
	// The config is read as the relaunch is admitted, the one step between the stop and the start.
	var closed atomic.Bool
	closeAtAdmission := func() {
		if _, listed := p.s.find("alpha"); !listed && closed.CompareAndSwap(false, true) {
			p.pipe.Closing()
			statusGone(t, p.host)
		}
	}
	p.onConfig.Store(&closeAtAdmission)
	done = make(chan struct{})
	go func() {
		defer close(done)
		p.s.finishHand(sess, e)
	}()
	select {
	case <-p.pipe.Refused():
	case <-done:
		t.Fatal("the hand ended without trying to relaunch on the closing host")
	}
	return p, done
}

// exitAndFinish lets the closing host go and waits for the hand to end.
func exitAndFinish(p *handShips, done <-chan struct{}) {
	p.pipe.Exit()
	<-done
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
	p, done := handOnAClosingHost(t, nil)
	exitAndFinish(p, done)

	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := p.s.find("alpha"); !ok || got.Options["skill-kind"] != "commodore" {
		t.Errorf("alpha = %v %v, want it relaunched as Commodore", ok, got.Options)
	}
}

func TestAHandThatStillCannotRelaunchLeavesTheShipLost(t *testing.T) {
	p, done := handOnAClosingHost(t, func(_ *handShips, e *handEntry) {
		e.req.Before = func(string) error { return errors.New("no room") }
	})
	exitAndFinish(p, done)

	if lostAt, _ := p.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
	if _, lerr := p.s.Resume(t.Context(), "alpha"); lerr != nil {
		t.Errorf("Resume = %v, want the lost ship back", lerr)
	}
}

func TestAHandWhoseHostNeverGoesLeavesTheShipLost(t *testing.T) {
	ctx, ranOut := context.WithCancel(t.Context())
	p, done := handOnAClosingHost(t, func(p *handShips, _ *handEntry) {
		p.s.hostGone = func() (context.Context, context.CancelFunc) { return ctx, func() {} }
	})
	ranOut()
	<-done

	if lostAt, _ := p.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
}

func TestAHandWhoseRelaunchIsRefusedLeavesTheShipLost(t *testing.T) {
	p, sess, e := readyHand(t)
	e.req.Autopilot = true // the dock has passed no probe

	p.s.finishHand(sess, e)

	if lostAt, _ := p.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
}

func TestAHandWhoseHostDiesAsItRelaunchesLeavesTheShipLost(t *testing.T) {
	p, sess, e := readyHand(t)
	p.pipe.DieOn(pipeproto.OpStartSession)

	p.reread(t, func() { p.s.finishHand(sess, e) })
	p.run(t)
	p.pass()

	if lostAt, _ := p.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
	if _, lerr := p.s.Resume(t.Context(), "alpha"); lerr != nil {
		t.Errorf("Resume = %v, want the lost ship back", lerr)
	}
}

func TestAHandWhoseRelaunchAnswerIsLostLeavesTheRunningShipAlone(t *testing.T) {
	p, sess, e := readyHand(t)
	p.pipe.CutReplyTo(pipeproto.OpStartSession)

	p.reread(t, func() { p.s.finishHand(sess, e) })
	p.run(t)
	p.pass()

	if _, ok := p.s.find("alpha"); !ok {
		t.Fatal("alpha is not running")
	}
	if lostAt, ended := p.lost(t, "alpha"); !lostAt.IsZero() || ended != 1 {
		t.Errorf("lost at %v with %d ends, want only the hand's own stop", lostAt, ended)
	}
}
