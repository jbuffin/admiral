// A Resume whose harness exited before its conversation started.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

// unkillableHost fails every kill while stuck.
type unkillableHost struct {
	sessionhost.SessionHost
	stuck *atomic.Bool
}

func (h unkillableHost) KillTarget(ctx context.Context, t sessionhost.Target) error {
	if h.stuck.Load() {
		return errors.New("the server did not answer")
	}
	return h.SessionHost.KillTarget(ctx, t)
}

// resumedUnstarted is a ship lost at noon whose Resume has started a harness that has not started its conversation.
func (r *wakeRig) resumedUnstarted(t *testing.T, pass func()) Ship {
	t.Helper()
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.LostAt = lostAtNoon })
	r.mustResume(t, sh.Session)
	r.started(t, 2)
	return sh
}

func (r *wakeRig) exitHarness(t *testing.T, status int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte(strconv.Itoa(status)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *wakeRig) paneDead(t *testing.T, session string) {
	t.Helper()
	waitUntil(t, "the harness to exit", func() bool {
		sess, ok := r.s.find(session)
		return ok && sess.PaneDead
	})
}

func (r *wakeRig) endings(t *testing.T, session string) []any {
	t.Helper()
	var reasons []any
	for _, l := range r.eventsOf(t, session, "ended") {
		reasons = append(reasons, l["reason"])
	}
	return reasons
}

var lostThenResumeFailed = []any{"lost", "resume_failed"}

func (r *wakeRig) stillLost(t *testing.T, sh Ship) {
	t.Helper()
	if got, ok := r.listed(sh.Session); !ok || got.Status != StatusLost {
		t.Errorf("%s is listed as %q (listed %v), want lost", sh.Session, got.Status, ok)
	}
}

func TestAResumeThatFailedIsClosedLaterWhenItsSessionWouldNotDie(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	r.s.Host = unkillableHost{r.s.Host, &stuck}
	pass, _ := r.running(t)
	sh := r.resumedUnstarted(t, pass)

	r.exitHarness(t, 0)
	r.paneDead(t, sh.Session)
	for range 3 {
		pass()
		r.stillLost(t, sh)
	}
	if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
		t.Fatalf("ended reasons while the session lives = %v, want %v", got, lostThenResumeFailed)
	}
	stuck.Store(false)
	pass()
	pass()

	if _, ok := r.s.find(sh.Session); ok {
		t.Errorf("the failed Resume's session is still there")
	}
	r.stillLost(t, sh)
	if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
		t.Errorf("ended reasons = %v, want %v", got, lostThenResumeFailed)
	}
}

func TestADismissThatGetsToAFailedResumesSessionClosesItWithTheShip(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	r.s.Host = unkillableHost{r.s.Host, &stuck}
	pass, _ := r.running(t)
	sh := r.resumedUnstarted(t, pass)
	r.exitHarness(t, 1)
	r.paneDead(t, sh.Session)
	pass()

	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("dismiss while the session will not die = %d %s, want 500", rec.Code, rec.Body)
	}
	r.stillLost(t, sh)
	stuck.Store(false)
	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}

	if _, ok := r.s.find(sh.Session); ok {
		t.Errorf("the failed Resume's session is still there")
	}
	r.wantNoRecord(t, sh, "after the Dismiss")
	if got := r.eventsOf(t, sh.Session, "dismissed"); len(got) != 1 {
		t.Errorf("dismissed outcomes = %v, want one", got)
	}
}

func TestAResumeFailureThatCannotBeSavedIsNeitherLoggedNorClosed(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.resumedUnstarted(t, pass)
	dir := filepath.Join(r.home, "launched")
	if err := testexe.ChmodDir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })

	r.exitHarness(t, 1)
	r.paneDead(t, sh.Session)
	pass()
	pass()

	if _, ok := r.s.find(sh.Session); !ok {
		t.Fatal("the session was closed though the failure could not be saved")
	}
	if got := r.endings(t, sh.Session); !slices.Equal(got, []any{"lost"}) {
		t.Fatalf("ended reasons = %v, want only the loss", got)
	}
	if err := testexe.ChmodDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pass()
	pass()

	r.stillLost(t, sh)
	if _, ok := r.s.find(sh.Session); ok {
		t.Errorf("the failed Resume's session is still there")
	}
	if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
		t.Errorf("ended reasons = %v, want %v", got, lostThenResumeFailed)
	}
}

func TestAResumeThatFailedWhileAdmiralWasDownIsLoggedOnce(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, halt := r.running(t)
	sh := r.resumedUnstarted(t, pass)
	halt()
	r.exitHarness(t, 1)
	r.paneDead(t, sh.Session)

	for range 2 { // the loss is months older than the failure's line, which a later start must still find
		r.s = r.restarted()
		pass, stop := r.running(t)
		<-r.s.Started()
		pass()
		pass()
		r.stillLost(t, sh)
		if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
			t.Fatalf("ended reasons = %v, want %v", got, lostThenResumeFailed)
		}
		stop()
	}
}

func TestADismissThatGetsToADeadResumeBeforeAnyPassDismissesTheLostShip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action string
		exit   int
	}{{"dismiss", 1}, {"dismiss", 0}, {"stop", 1}, {"stop", 0}} {
		t.Run(fmt.Sprintf("%s after exit %d", tc.action, tc.exit), func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, halt := r.running(t)
			sh := r.resumedUnstarted(t, pass)
			halt()
			r.exitHarness(t, tc.exit)
			r.paneDead(t, sh.Session)

			if rec := r.post(t, "/api/ships/"+sh.Session+"/"+tc.action); rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %s, want 200", tc.action, rec.Code, rec.Body)
			}
			if _, ok := r.listed(sh.Session); ok {
				t.Errorf("%s is still listed", sh.Session)
			}
			if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
				t.Errorf("ended reasons = %v, want %v", got, lostThenResumeFailed)
			}
			if got := r.eventsOf(t, sh.Session, "dismissed"); len(got) != 1 {
				t.Errorf("%d dismissed outcomes, want one: %v", len(got), got)
			}
			if got := r.eventsOf(t, sh.Session, "stopped"); len(got) != 0 {
				t.Errorf("stopped outcomes = %v, want none: the ship was already lost", got)
			}
		})
	}
}

// lostPair is two lost ships whose records name one conversation; the first reserves a phone, so its Resume can be held.
func (r *wakeRig) lostPair(t *testing.T) (first, second Ship) {
	t.Helper()
	pass, _ := r.running(t)
	first = r.mustLaunch(t, func(q *launcher.Request) { q.Resources = []string{"phone"} })
	second = r.mustLaunch(t, nil)
	rec, _ := r.launchRecord(t, first.Name)
	r.amendRecordFile(t, second.Name, func(o *moor.LaunchRecord) { o.Conversation = rec.Conversation })
	r.writeTranscript(t, first)
	r.writeTranscript(t, second)
	r.started(t, 2)
	r.kill(t, first.Session)
	r.kill(t, second.Session)
	pass()
	pass()
	r.stillLost(t, first)
	r.stillLost(t, second)
	return first, second
}

func TestAResumeIsRefusedWhenAnotherShipTookItsConversationMeanwhile(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	first, second := r.lostPair(t)
	entered, release := r.holdReserve(t)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- r.post(t, "/api/ships/"+first.Session+"/resume") }()
	select {
	case <-entered:
	case rec := <-done:
		t.Fatalf("POST resume = %d %s before it took the ship's resource, want it to be resuming", rec.Code, rec.Body)
	}
	r.mustResume(t, second.Session)
	release()

	if rec := <-done; rec.Code != http.StatusConflict {
		t.Errorf("the other Resume = %d %s, want 409", rec.Code, rec.Body)
	}
	r.stillLost(t, first)
	if _, ok := r.s.find(first.Session); ok {
		t.Errorf("%s has a session, want one ship in the conversation", first.Session)
	}
}

func TestAResumeUnderWayHoldsItsConversation(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	first, second := r.lostPair(t)
	r.s.relaunchingLost.Store(first.Session, true) // as a Resume holds it from before its session starts

	if rec := r.post(t, "/api/ships/"+second.Session+"/resume"); rec.Code != http.StatusConflict {
		t.Errorf("POST resume = %d %s, want 409", rec.Code, rec.Body)
	}
}

// holdReserve holds the next launch where it takes its resources, which is before it commits to its session.
func (r *wakeRig) holdReserve(t *testing.T) (entered chan struct{}, release func()) {
	t.Helper()
	hold := make(chan struct{})
	r.mu.Lock()
	r.hold, r.entered, r.once = hold, make(chan struct{}), sync.Once{}
	entered = r.entered
	r.mu.Unlock()
	release = sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	return entered, release
}

func TestAResumeTheFleetHasNotAcceptedTheRisksForLeavesAnItemOnlyWhenNobodyIsThereToReadIt(t *testing.T) {
	t.Parallel()
	for name, byActor := range map[string]bool{"by hand": false, "by AdmiralBot": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, nil)
			r.writeTranscript(t, sh)
			r.loses(t, pass, sh)
			r.s.RiskAccepted = func(string, string) (string, bool, error) { return "darwin", false, nil }

			req := httptest.NewRequest("POST", "/api/ships/"+sh.Session+"/resume", nil)
			if byActor {
				req = req.WithContext(actor.WithFleet(context.Background(), "work"))
			}
			rec := httptest.NewRecorder()
			mux := http.NewServeMux()
			r.s.Routes(mux)
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusConflict {
				t.Fatalf("POST resume = %d %s, want 409", rec.Code, rec.Body)
			}

			in := &inbox.Service{Home: r.home, Hub: server.NewHub()}
			in.Refresh()
			b, _ := json.Marshal(in.List())
			var all []struct{ Kind, Title string }
			if err := json.Unmarshal(b, &all); err != nil {
				t.Fatal(err)
			}
			var items []string
			for _, it := range all {
				if it.Kind == "risk_unaccepted" {
					items = append(items, it.Title)
				}
			}
			switch {
			case !byActor && len(items) != 0:
				t.Errorf("Inbox items = %v, want none", items)
			case byActor && (len(items) != 1 || !strings.Contains(items[0], sh.Name)):
				t.Errorf("Inbox items = %v, want one naming %s", items, sh.Name)
			}
		})
	}
}

func TestAResumeOfACrewMemberShipKeepsItsModelAfterTheMemberIsDeleted(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	file := filepath.Join(r.home, "fleets", "work", "crew", "coder.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "---\nname: coder\nrole: scribe\npick-me-when: code is wanted\nmodel: member-model-1\n---\nYou code.\n"
	if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Member, q.Model = "coder", "" })
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}

	r.mustResume(t, sh.Session)

	if argv := r.resumed(t, sh); !slices.Contains(argv, "member-model-1") {
		t.Errorf("argv = %q, want the model the member had at launch", argv)
	}
}

func TestAResumeLooksAgainForARolloutTheListDidNotFind(t *testing.T) {
	t.Parallel()
	const thread = "01a1cc45-4c41-7913-b762-947f749d8821"
	r := newWakeRig(t, 0)
	codexHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(r.home, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	fleet := &r.s.Launcher.Config().Fleets[0]
	fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: "codex", Executable: fleet.Harnesses[0].Executable, Found: true,
		Env: map[string]string{"CODEX_HOME": codexHome}})
	// Stands in for `admiral codex-pane`, so the fake harness runs as Codex.
	testexe.Write(t, filepath.Join(r.home, "bin", "admiral"), "#!/bin/sh\nshift 4\nexec \"$@\"\n")
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Harness = "codex" })
	rec, _ := r.launchRecord(t, sh.Name)
	r.amendRecordFile(t, sh.Name, func(o *moor.LaunchRecord) { o.Conversation = thread })
	r.loses(t, pass, sh)
	if o := r.offered(t, sh.Session); o != "fresh" {
		t.Fatalf("recover = %q with no rollout, want fresh", o)
	}
	writeTranscript(t, filepath.Join(codexHome, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+thread+".jsonl"),
		fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"timestamp":"2026-11-11T20:20:56.023Z"}}`, thread, resolved(rec.Dir)))

	r.mustResume(t, sh.Session)
}
