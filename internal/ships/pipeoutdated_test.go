package ships

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestAnOutdatedHostRefusesLaunchResumeAndWakeAndWritesNothing(t *testing.T) {
	t.Parallel()
	freeform := launcher.Request{Fleet: "work", Harness: "claude", Skill: launcher.Skill{Kind: "none"}}
	for name, start := range map[string]func(*pipeShips) *launcher.Error{
		"a launch before the first read": func(p *pipeShips) *launcher.Error {
			req := freeform
			req.Dir = p.work
			_, lerr := p.s.Launch(t.Context(), req)
			return lerr
		},
		"a launch that needs no host": func(p *pipeShips) *launcher.Error {
			req := freeform
			req.Clone = true
			_, lerr := p.s.Launch(t.Context(), req)
			return lerr
		},
		"resume":     func(p *pipeShips) *launcher.Error { _, lerr := p.s.Resume(t.Context(), "alpha"); return lerr },
		"resume all": func(p *pipeShips) *launcher.Error { _, lerr := p.s.ResumeAll(t.Context()); return lerr },
		"wake":       func(p *pipeShips) *launcher.Error { _, lerr := p.s.Wake(t.Context(), "alpha", ""); return lerr },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPipeShips(t)
			lostAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			p.record(t, "alpha", firstConversation, lostAt)
			p.pipe.Outdate("0.9.0")

			lerr := start(p)
			if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseHostOutdated || lerr.Wait != launcher.WaitHostOutdated {
				t.Fatalf("refusal = %+v, want 409 host_outdated that waits", lerr)
			}
			if body := lerr.Body(); body["cause"] != launcher.CauseHostOutdated {
				t.Errorf("body = %v, want the cause in it", body)
			}
			records := p.s.launchRecords()
			if len(records) != 1 || !records[0].LostAt.Equal(lostAt) || p.pipe.Starts() != 0 {
				t.Errorf("records %+v and %d hosts started, want nothing changed", records, p.pipe.Starts())
			}
			if made, err := os.ReadDir(p.work); err != nil || len(made) != 0 {
				t.Errorf("checkout root holds %v, %v, want nothing", made, err)
			}
		})
	}
}

func TestTheShipsOfAnOutdatedHostAreNeverLost(t *testing.T) {
	p := newPipeShips(t)
	p.record(t, "alpha", firstConversation, time.Time{})
	// Read first: an unread server is passed over before it is asked about any session.
	if err := p.host.AwaitRead(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	p.pipe.Outdate("0.9.0")
	p.s.detectLost(t.Context(), map[string]bool{})
	if r := p.s.launchRecords(); len(r) != 1 || !r[0].LostAt.IsZero() {
		t.Errorf("records = %+v, want alpha as it was", r)
	}
}

func TestOnAnOutdatedHostAReturnToPortAndAFeedbackRoundStayHeld(t *testing.T) {
	p := newPipeShips(t)
	p.s.Launcher.Config().MaxShips = 1
	p.record(t, "alpha", firstConversation, time.Time{})
	rec := moor.Record{Name: "alpha", Session: "alpha", Fleet: "work", Harness: "claude", Checkout: p.work,
		Skill: moor.Skill{Kind: "none"}, PRs: []string{"1"}, Resume: "/implement resume run-1"}
	if err := moor.Write(p.s.Launcher.Home, rec); err != nil {
		t.Fatal(err)
	}
	// A feedback round runs on autopilot, which needs the guard and the advisor proven.
	store := capabilities.Open(p.s.Launcher.Home)
	passed := capabilities.Result{Passed: true, At: time.Now()}
	if err := errors.Join(store.RecordVersion("work", "claude", "1.0.0", time.Now()),
		store.Record("work", "claude", "1.0.0", capabilities.AutopilotGuard, passed),
		store.Record("work", "claude", "1.0.0", capabilities.JudgeNoTools, passed),
		store.Record("work", "claude", "1.0.0", capabilities.JudgeNoNetwork, passed)); err != nil {
		t.Fatal(err)
	}
	p.pipe.Outdate("0.9.0")
	if !p.s.returnMerged(rec, "", nil) {
		t.Error("returnMerged let the ship sail off, want it still moored for a later poll")
	}
	round := func() (Ship, *launcher.Error) {
		return p.s.wake("alpha", func(moor.Record) string { return "feedback" }, "feedback", "1", "", nil)
	}
	_, lerr := round()
	if lerr == nil || waitingText(lerr) != launcher.WaitHostOutdated {
		t.Errorf("feedback round refusal = %+v, want it to wait for the restart", lerr)
	}

	p.pipe.Update()
	// The dial anything asking for the host makes, so the test does not wait out the next one.
	if err := sessionhost.Outdated(t.Context(), p.host); err != nil {
		t.Fatalf("after the update: %v", err)
	}
	if err := p.host.AwaitRead(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if _, lerr := round(); lerr != nil {
		t.Fatalf("the same round after the update = %+v, want it through", lerr)
	}
	if has, err := p.host.HasSession(t.Context(), "alpha"); err != nil || !has {
		t.Errorf("alpha's session on the updated host = %v, %v, want it started", has, err)
	}
}

func TestAHandOverOnAnOutdatedHostIsRefusedWithItsCause(t *testing.T) {
	p := newPipeShips(t)
	p.pipe.Outdate("0.9.0")
	mux := http.NewServeMux()
	p.s.Routes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/alpha/commodore", strings.NewReader(`{}`)))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"cause":"host_outdated"`) {
		t.Errorf("hand = %d %s, want 409 host_outdated", rec.Code, rec.Body)
	}
}
