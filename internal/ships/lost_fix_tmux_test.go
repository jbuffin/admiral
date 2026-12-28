// The launch record's failure and race paths: what is logged and removed stays true when a write fails or two act at once.
package ships

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestLostFixAMarkThatCannotBeWrittenLogsNothingUntilItCan(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	log := &lockedLog{}
	r.s.Log = log
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)
	pass()
	dir := filepath.Join(r.home, "launched")
	if err := testexe.ChmodDir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })

	r.kill(t, sh.Session)
	pass()
	pass()
	r.s.Outcomes.Flush()
	if ended := outcomeLines(t, r.home, sh.Session, "ended"); len(ended) != 0 {
		t.Errorf("ended = %v with the mark not on disk, want none", ended)
	}
	if n := strings.Count(log.String(), "launch record cannot be written"); n != 1 {
		t.Errorf("the failed mark was logged %d times, want once", n)
	}

	if err := testexe.ChmodDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pass()
	r.wantLost(t, sh)
}

// breakOutcomes makes every outcome write fail until the returned func.
func (r *wakeRig) breakOutcomes(t *testing.T) (mend func()) {
	t.Helper()
	r.s.Outcomes.Flush()
	dir := filepath.Join(r.home, "outcomes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".aside"); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(r.home, "not-a-directory")
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(broken, dir); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		r.s.Outcomes.Flush()
		// Renamed over in one step: with the path ever absent, the writer recreates the directory.
		if err := os.Symlink(dir+".aside", dir+".new"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir+".new", dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLostFixAnEndedThatFailedToWriteIsWrittenOnALaterPass(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)
	mend := r.breakOutcomes(t)
	r.kill(t, sh.Session)
	pass()
	pass()
	mend()

	pass()
	r.wantLost(t, sh)
	pass()
	r.wantLost(t, sh)
}

func TestLostFixDismissingAShipWhoseEndedFailedWritesItFirst(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, halt := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)
	mend := r.breakOutcomes(t)
	r.kill(t, sh.Session)
	pass()
	pass()
	halt() // no later pass: Dismiss alone has to write it
	mend()

	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != 200 {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
	r.s.Outcomes.Flush()
	ended, dismissed := outcomeLines(t, r.home, sh.Session, "ended"), outcomeLines(t, r.home, sh.Session, "dismissed")
	if len(ended) != 1 || len(dismissed) != 1 {
		t.Errorf("ended = %v, dismissed = %v, want one of each", ended, dismissed)
	}
}

// Both requests found the ship before either removed it, which is what two clicks at once do.
func TestLostFixTwoDismissalsAtOnceWriteOneAndSpareTheNextShip(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.kill(t, sh.Session)
	pass()
	pass()
	found, ok := r.s.lostRecord(sh.Session)
	if !ok {
		t.Fatal("the ship is not lost")
	}
	dismiss := func() {
		r.s.dismissLost(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/ships/"+sh.Session+"/dismiss", nil), found)
	}
	dismiss()
	next := found
	next.Launched, next.LostAt = "2030-01-01T00:00:00Z", time.Time{}
	if err := moor.WriteLaunch(r.home, next); err != nil {
		t.Fatal(err)
	}
	dismiss()

	r.s.Outcomes.Flush()
	if got := outcomeLines(t, r.home, sh.Session, "dismissed"); len(got) != 1 {
		t.Errorf("dismissed outcomes = %v, want one", got)
	}
	r.wantRecord(t, sh)
}

func TestLostFixALostShipsAutoMergeIsTheLiveSwitch(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	pass()
	if status, msg := r.s.setAutoMerge(sh.Session, true); status != 0 {
		t.Fatalf("setAutoMerge = %d %s", status, msg)
	}
	r.kill(t, sh.Session)
	pass()
	pass()

	if got, _ := r.listed(sh.Session); !got.AutoMerge {
		t.Errorf("listed = %+v, want auto-merge on", got)
	}
	if rec, _ := r.s.lostRecord(sh.Session); !rec.AutoMerge {
		t.Error("the record says auto-merge is off, want on")
	}
}

func TestLostFixALaunchNeverListedStopsCountingAsMoving(t *testing.T) {
	t.Parallel()
	s := &Service{unseen: map[string]time.Time{"new": time.Now(), "old": time.Now().Add(-2 * listedWithin)}}
	if !s.moving("new") {
		t.Error("a launch tmux has not listed yet is not moving")
	}
	if s.moving("old") {
		t.Error("a launch unlisted past listedWithin still counts as moving")
	}
}

func TestLostFixAWakesOwnWordsAreInItsRecord(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 2)

	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "  fix the review comment ")
	if lerr != nil {
		t.Fatal(lerr)
	}

	rec, _ := r.launchRecord(t, sh.Name)
	if rec.WakeText != "fix the review comment" || rec.By != "hand" || rec.PR != "" || rec.Round != 3 {
		t.Errorf("record = text %q, by %q, PR %q, round %d; want the words, hand, no PR, 3", rec.WakeText, rec.By, rec.PR, rec.Round)
	}
}

func TestLostFixARoundOnAPRRecordsWhoStartedItAndThePR(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 0)

	sh, lerr := r.s.wake("saltpaw", func(moor.Record) string { return "go" }, "hand", wakePR, "", nil)
	if lerr != nil {
		t.Fatal(lerr)
	}

	rec, _ := r.launchRecord(t, sh.Name)
	if rec.By != "hand" || rec.PR != wakePR || rec.Round != 1 || rec.WakeText != "" {
		t.Errorf("record = %+v, want hand, the PR, round 1 and no words", rec)
	}
}

func TestLostFixAStacksLayersAreInItsRecord(t *testing.T) {
	t.Parallel()
	layers := []string{layerURL(5), layerURL(6)}
	for name, ask := range map[string]func(q *launcher.Request){
		"this station's stack": func(q *launcher.Request) { q.Source, q.OrderID, q.Stack, q.Prompt = "s", livePR7, true, "" },
		"another station's": func(q *launcher.Request) {
			q.Source, q.OrderID, q.OrderStation, q.Prompt = "s", "o1", "peer", ""
			q.Order = &launcher.SentOrder{Text: "review it", Layers: layers}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			r.s.Orders = layeredOrder{layerPRs: layers}

			sh := r.mustLaunch(t, ask)

			if rec, _ := r.launchRecord(t, sh.Name); !slices.Equal(rec.Layers, layers) {
				t.Errorf("layers = %q, want %q", rec.Layers, layers)
			}
		})
	}
}

func TestLostFixARunningShipWithNoRecordGetsOneOnALaterPass(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	blocked := filepath.Join(r.home, "launched")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil) // its record write fails
	ended := r.mustLaunch(t, nil)
	r.tmux(t, "set-option", "-w", "-t", "="+ended.Session+":", "remain-on-exit", "on")
	tmuxtest.Respawn(t, r.s.Launcher.Tmux, r.s.Launcher.Socket, "="+ended.Session+":", "false")
	waitUntil(t, ended.Session+" to be anchored", func() bool {
		pass()
		// The pane Respawn ends reads as anchored too, so only the exit status shows the new program is over.
		sess, _ := r.s.find(ended.Session)
		got, ok := r.listed(ended.Session)
		return ok && sess.ExitStatus == 1 && got.Status == StatusAnchored
	})
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}

	pass()

	rec, ok := r.launchRecord(t, sh.Name)
	if !ok || !slices.Contains(rec.Unknown, "effort") {
		t.Errorf("record = %+v, %v, want one with the unknown fields marked", rec, ok)
	}
	r.wantNoRecord(t, ended, "of a ship that ended")
}

func TestLostFixASocketThatErrorsIsAskedOnceAPass(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	dir := t.TempDir()
	refuse, asked := filepath.Join(dir, "refuse"), filepath.Join(dir, "asked")
	tmux := filepath.Join(dir, "tmux")
	script := "#!/bin/sh\ncase \"$*\" in *has-session*) if [ -f '" + refuse + "' ]; then echo >>'" + asked +
		"'; echo 'permission denied' >&2; exit 1; fi;; esac\nexec '" + r.s.Launcher.Tmux + "' \"$@\"\n"
	if err := testexe.WriteFile(tmux, script); err != nil {
		t.Fatal(err)
	}
	r.s.Launcher.Tmux = tmux
	pass, halt := r.running(t)
	first, second := r.mustLaunch(t, nil), r.mustLaunch(t, nil)
	pass()
	halt()
	r.s.dropLaunch(first.Session) // listed with no record, so the backfill asks about it
	r.kill(t, second.Session)
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refuse, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	r.s.checkLaunches(context.Background())

	calls, err := os.ReadFile(asked)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(calls), "\n"); n != 1 {
		t.Errorf("the socket was asked %d times in one pass, want once", n)
	}
}

// oneUnreadFleet is a host that has read every fleet's server but one.
type oneUnreadFleet struct {
	sessionhost.SessionHost
	unread string
}

func (oneUnreadFleet) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, nil }
func (oneUnreadFleet) Unreadable() []string                               { return nil }
func (h oneUnreadFleet) ReadFor(fleet string) bool                        { return fleet != h.unread }
func (oneUnreadFleet) ReadAll() bool                                      { return false }

func TestLostFixAnUnreadFleetIsNotAskedAndHoldsNoOtherFleet(t *testing.T) {
	testexe.NeedPOSIXShell(t)
	t.Parallel()
	f := mooredService(t, nil)
	dir, err := os.MkdirTemp("/tmp", "ur") // a fleet's socket path must fit in a unix socket's 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f.s.Launcher.Home = dir
	asked, tmux := filepath.Join(dir, "asked"), filepath.Join(dir, "tmux")
	script := "#!/bin/sh\necho \"$*\" >>'" + asked + "'; echo 'no server running' >&2; exit 1\n"
	if err := testexe.WriteFile(tmux, script); err != nil {
		t.Fatal(err)
	}
	f.s.Launcher.Tmux, f.s.Launcher.Fleets = tmux, struct{ launcher.Fleets }{}
	f.s.Host = oneUnreadFleet{f.s.Host, "work"}
	for _, fleet := range []string{"work", "home"} {
		sock, lerr := f.s.Launcher.FleetServer(fleet)
		if lerr != nil {
			t.Fatal(lerr)
		}
		r := moor.LaunchRecord{Record: moor.Record{Name: fleet + "-ship", Session: fleet + "-ship", Fleet: fleet, Harness: "claude"}, Socket: sock}
		if err := moor.WriteLaunch(dir, r); err != nil {
			t.Fatal(err)
		}
	}

	f.s.checkLaunches(context.Background())

	status := map[string]string{}
	for _, sh := range f.s.List() {
		status[sh.Session] = sh.Status
	}
	if status["home-ship"] != StatusLost || status["work-ship"] == StatusLost {
		t.Errorf("statuses = %v, want only home-ship lost", status)
	}
	calls, err := os.ReadFile(asked)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calls), "work.sock") || !strings.Contains(string(calls), "home.sock") {
		t.Errorf("tmux was asked %q, want home's socket only", calls)
	}
}
