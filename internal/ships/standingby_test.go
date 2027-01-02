// A ship whose turn ended with nothing to answer shows standing_by on the wire, and every gate that meant live still lets it through.
package ships

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// saltpawOnWire is the wire body of saltpaw from GET /api/ships.
func saltpawOnWire(t *testing.T, r *nextRig) (raw map[string]json.RawMessage, ok bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships", nil))
	var got struct{ Ships []json.RawMessage }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("GET /api/ships = %d %s", rec.Code, rec.Body)
	}
	for _, b := range got.Ships {
		var one map[string]json.RawMessage
		if json.Unmarshal(b, &one) == nil && string(one["session"]) == `"saltpaw"` {
			return one, true
		}
	}
	return nil, false
}

// wantOnWire waits for saltpaw to show the status and reason, and returns its wire body.
func (r *nextRig) wantOnWire(t *testing.T, status, reason string) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	waitUntil(t, "saltpaw to show "+status+" for "+reason, func() bool {
		var ok bool
		raw, ok = saltpawOnWire(t, r)
		return ok && string(raw["status"]) == `"`+status+`"` && string(raw["reason"]) == `"`+reason+`"`
	})
	return raw
}

func TestAShipWhoseTurnEndedShowsStandingByUnlessItsReportOrItsWaitSaysItNeedsYou(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, result, state, reason string
		prs                         []string
		wantStatus                  string
	}{
		{"a plain stop with no report", "", "needs_you", "stop", nil, "standing_by"},
		{"a plain stop with a done report and no PR", "done", "needs_you", "stop", nil, "standing_by"},
		{"a plain stop with a partial report", "partial", "needs_you", "stop", []string{livePR7}, "needs_you"},
		{"a plain stop with a failed report", "failed", "needs_you", "stop", []string{livePR7}, "needs_you"},
		{"a question", "", "needs_you", "question", nil, "needs_you"},
		{"a permission prompt", "", "needs_you", "permission:Bash", nil, "needs_you"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			tmuxtest.Go(t, r.s.Run)
			if c.result != "" {
				r.writeReport(t, c.result, c.prs...)
				if len(c.prs) > 0 {
					waitUntil(t, "GitHub to confirm the PR", func() bool { s, _, _ := r.wire(t); return len(s.OpenPRs) == 1 })
				}
			}
			r.turn(t, c.state, c.reason)

			raw := r.wantOnWire(t, c.wantStatus, c.reason)
			if string(raw["stop_since"]) == "" || string(raw["stop_since"]) == `""` {
				t.Errorf("stop_since = %s, want the stop's time on the wire whatever the status", raw["stop_since"])
			}
		})
	}
}

func TestAStandingByShipKeepsItsStopIDOnTheWire(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	id := r.endTurn(t)

	raw := r.wantOnWire(t, "standing_by", "stop")
	if got := string(raw["stop_id"]); got != `"`+id+`"` {
		t.Errorf("stop_id = %s, want %q", got, id)
	}
}

func TestAShipComesBackFromStandingByToUnderwayWhenItsNextTurnStarts(t *testing.T) {
	t.Parallel()
	r := newNextRig(t)
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")

	r.turn(t, "working", "")
	waitUntil(t, "saltpaw to be underway", func() bool {
		raw, ok := saltpawOnWire(t, r)
		return ok && string(raw["status"]) == `"underway"`
	})
}

func TestAShipWhoseReportIsRewrittenToPartialStopsShowingStandingByAtItsNextStop(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	tmuxtest.Go(t, r.s.Run)
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")

	r.turn(t, "working", "")
	r.writeReport(t, "partial", livePR7)
	waitUntil(t, "GitHub to confirm the PR", func() bool { s, _, _ := r.wire(t); return len(s.OpenPRs) == 1 })
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "needs_you", "stop")
}

func TestNextTypesAtAStandingByShipsPrompt(t *testing.T) {
	t.Parallel()
	r := newNextRig(t)
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")

	rec := r.next("saltpaw", `{"text":"now update the docs"}`, "work")
	if rec.Code != http.StatusOK {
		t.Fatalf("next = %d %s, want 200 for a standing_by ship", rec.Code, rec.Body)
	}
	waitUntil(t, "the text at the prompt", func() bool { return strings.Contains(r.pane(t), "now update the docs") })
}

func TestTypeResumeTypesAtAStandingByShipsPrompt(t *testing.T) {
	t.Parallel()
	r := newNextRig(t)
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")

	afloat, typed, err := r.s.TypeResume("saltpaw", "/commodore resume run-7")
	if err != nil || !afloat || !typed {
		t.Fatalf("TypeResume = afloat %v, typed %v, err %v; want the text typed at a standing_by ship", afloat, typed, err)
	}
	waitUntil(t, "the resume at the prompt", func() bool { return strings.Contains(r.pane(t), "/commodore resume run-7") })
}

func TestAnAdmiralBotMessageIsAcceptedAndTypedForAStandingByShip(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.endTurn(t)
	r.wantOnWire(t, "standing_by", "stop")

	r.mustSend(t, "alpha")
	r.delivered(t, "alpha")
}

func TestAMergedPRNoticeStillReachesAStandingByShip(t *testing.T) {
	t.Parallel()
	r := newMsgRig(t, newNextRig(t))
	r.endTurn(t)
	r.wantOnWire(t, "standing_by", "stop")

	if _, ok := r.s.addPRNotice("saltpaw", "PR acme/widgets#7 merged"); !ok {
		t.Fatal("addPRNotice refused a standing_by ship, want the notice stored")
	}
	if msgs := r.s.State.AdmiralBotMessages("saltpaw"); len(msgs) != 1 || !msgs[0].Notice {
		t.Errorf("messages = %+v, want the one notice", msgs)
	}
}

func TestAStalledShipThatShowsStandingByIsStillNudged(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.autopilot(t)
	r.stop(t)
	r.wantOnWire(t, "standing_by", "stop")
	r.advance(stallWaitDefault)

	r.nudged(t, 1)
}

func TestAStandingByShipStillCountsTowardTheAutopilotCap(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t, 1)
	w.launchRound(t, 0)
	w.started(t, 1)
	mux := http.NewServeMux()
	w.s.Routes(mux)
	r := &nextRig{wakeRig: w, mux: mux}
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")

	_, lerr := w.s.Launch(context.Background(), w.keyReq(func(q *launcher.Request) { q.Autopilot = true }))
	if lerr == nil || lerr.Cause != launcher.CauseCap {
		t.Fatalf("Launch = %v, want the autopilot cap to refuse it while a standing_by ship holds the only slot", lerr)
	}
}

func TestAShipThatHasNotStartedOrSitsIdleStaysNeedsYou(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"not_started", "idle"} {
		if StandsBy(StatusNeedsYou, reason, "", nil) {
			t.Errorf("a needs_you ship with reason %q stands by, want it to stay needs_you", reason)
		}
	}
}

// askItem puts an unanswered question from saltpaw in the Inbox.
func (r *liveRig) askItem(t *testing.T, id string) {
	t.Helper()
	dir := filepath.Join(r.home, "inbox", "saltpaw")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(`{"version":1,"id":"`+id+`","kind":"question"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// answerItem answers it, dated after the latest report by the given time, which may be negative.
func (r *liveRig) answerItem(t *testing.T, id string, after time.Duration) {
	t.Helper()
	path := filepath.Join(r.home, "inbox", "saltpaw", id+".answer.json")
	// Dated before the rename, so no pass sees the answer under another time.
	if err := os.WriteFile(path+".tmp", []byte(`{"version":1,"id":"`+id+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	at := r.stamp.Add(after)
	if err := os.Chtimes(path+".tmp", at, at); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// reportListing writes the report and waits until Admiral has read it.
func (r *liveRig) reportListing(t *testing.T, result string, inbox []string) {
	t.Helper()
	r.writeReportListing(t, result, inbox, livePR7)
	waitUntil(t, "GitHub to confirm the PR", func() bool { s, _, _ := r.wire(t); return len(s.OpenPRs) == 1 })
}

func TestAShipWhosePartialReportHasBeenAnsweredStandsByAtThatStopAndLaterOnes(t *testing.T) {
	t.Parallel()
	const item = "missions-page-1798-q4"
	r := newLiveRig(t, false)
	tmuxtest.Go(t, r.s.Run)
	r.askItem(t, item)
	r.reportListing(t, "partial", []string{item})
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "needs_you", "stop")

	r.answerItem(t, item, time.Second)
	r.wantOnWire(t, "standing_by", "stop")

	r.turn(t, "working", "")
	waitUntil(t, "saltpaw to be underway", func() bool { s, _, ok := r.wire(t); return ok && s.Status == StatusUnderway })
	r.turn(t, "needs_you", "stop")
	r.wantOnWire(t, "standing_by", "stop")
}

func TestAShipStillNeedsYouWhenItsAnswersDoNotSettleItsReport(t *testing.T) {
	t.Parallel()
	const after, before = time.Second, -time.Second
	for _, c := range []struct {
		name, result string
		listed       []string
		answers      map[string]time.Duration
	}{
		{"failed with every item answered", "failed", []string{"q-1"}, map[string]time.Duration{"q-1": after}},
		{"partial that lists no inbox", "partial", nil, map[string]time.Duration{"q-1": after}},
		{"partial with an empty inbox", "partial", []string{}, map[string]time.Duration{"q-1": after}},
		{"partial with one of two unanswered", "partial", []string{"q-1", "q-2"}, map[string]time.Duration{"q-1": after}},
		{"partial with an answer older than the report", "partial", []string{"q-1"}, map[string]time.Duration{"q-1": before}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			tmuxtest.Go(t, r.s.Run)
			r.askItem(t, "q-1")
			r.askItem(t, "q-2")
			r.reportListing(t, c.result, c.listed)
			for id, d := range c.answers {
				r.answerItem(t, id, d)
			}
			r.turn(t, "needs_you", "stop")
			r.wantOnWire(t, "needs_you", "stop")
		})
	}
}

func TestAnAnsweredPartialReportDoesNotHideACrewBoatThatNeedsYou(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	tmuxtest.Go(t, r.s.Run)
	r.askItem(t, "q-1")
	r.reportListing(t, "partial", []string{"q-1"})
	r.answerItem(t, "q-1", time.Second)
	r.turn(t, "needs_you", "stop")

	for _, args := range [][]string{
		{"new-window", "-d", "-t", "=saltpaw:", "-n", "mate", "sleep", "600"},
		{"set-option", "-w", "-t", "=saltpaw:mate", "@admiral-crew-name", "mate"},
		{"set-option", "-w", "-t", "=saltpaw:mate", "@admiral-harness", "claude"},
		{"set-option", "-p", "-t", "=saltpaw:mate", "@admiral-state", "needs_you"},
	} {
		if out, err := exec.Command(r.s.Launcher.Tmux, append([]string{"-S", r.s.Launcher.Socket}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	waitUntil(t, "the crew boat to need the engineer", func() bool {
		_ = r.s.Host.Sync(context.Background())
		_, raw, ok := r.wire(t)
		return ok && strings.Contains(string(raw["crew"]), `"needs_you"`)
	})
	if s, _, _ := r.wire(t); s.Status != StatusNeedsYou {
		t.Errorf("status = %q, want needs_you while a crew boat needs the engineer", s.Status)
	}
}

func TestAPartialReportWithAnUnansweredItemOutlastsANewTurnAndAnOpenShell(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	live := &liveRig{nextRig: r.nextRig, stamp: time.Now()}
	live.askItem(t, "q-1")
	live.writeReportListing(t, "partial", []string{"q-1"})
	r.openShell(t)
	r.stop(t)
	r.wantOnWire(t, "needs_you", "stop")

	r.nextTurn(t)
	r.wantOnWire(t, "needs_you", "stop")
}
