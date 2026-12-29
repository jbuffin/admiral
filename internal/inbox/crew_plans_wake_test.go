package inbox_test

// No scope stays working, and no proposal waits in the overflow, without something to wake it.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

const readCap = 1 << 20

type planLoop struct {
	s       *inbox.Service
	called  chan string
	changes chan struct{}
}

// loop runs a Service on the rig's home, and tells the test each model call it makes.
func (r *planRig) loop() planLoop {
	l := planLoop{called: make(chan string, 64), changes: make(chan struct{}, 1)}
	l.s = &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet, After: r.clock.after, OnChange: func() {
		select {
		case l.changes <- struct{}{}:
		default:
		}
	}}
	r.wire(l.s)
	l.s.Judge = func(ctx context.Context, c judge.Choice, call judge.Call) (judge.Reply, error) {
		reply, err := r.judge.judge(ctx, c, call)
		m := planHeader.FindStringSubmatch(call.Prompt)
		l.called <- m[1]
		return reply, err
	}
	tmuxtest.Go(r.t, l.s.Run)
	return l
}

// startNote leaves one scope due in 15s, and gives the loop's timer for it.
func (r *planRig) startNote() (planLoop, armed) {
	r.t.Helper()
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	l := r.loop()
	return l, <-r.clock.waits
}

func (r *planRig) fire(w armed) {
	r.clock.advance(w.d)
	w.fire <- r.clock.now()
}

// fireUntilCalled fires every wait until a model call is made: each pass of the loop drops the wait before it, and the
// number of passes a change on disk causes depends on how its events arrive.
func (r *planRig) fireUntilCalled(l planLoop) string {
	for {
		select {
		case member := <-l.called:
			return member
		case w := <-r.clock.waits:
			// The call is sent before the wait that follows it, so a wait with a call pending is left armed.
			select {
			case member := <-l.called:
				r.clock.waits <- w
				return member
			default:
				r.fire(w)
			}
		}
	}
}

func (l planLoop) scopeState(t *testing.T, member string) string {
	t.Helper()
	for _, it := range l.s.List() {
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		var p planItem
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err)
		}
		for _, sc := range p.CrewNotes.Scopes {
			if sc.Member == member {
				return sc.State
			}
		}
	}
	return ""
}

func (l planLoop) waitReady(t *testing.T, member string) {
	t.Helper()
	for l.scopeState(t, member) != "ready" {
		<-l.changes
	}
}

func TestAScopeThatFallsDueDuringAnothersModelCallIsPlanned(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.fillScope("cooper", "", []string{savedFact})
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.clock.advance(50 * time.Second) // bosun's longest wait now ends before cooper's quiet one
	r.propose(proposed("cooper", "", "the hull needs tar"))
	r.judge.during = func(planCall) { r.clock.advance(30 * time.Second) }
	l := r.loop()

	got := []string{r.fireUntilCalled(l), <-l.called}
	if !slices.Equal(got, []string{"bosun", "cooper"}) {
		t.Fatalf("model calls = %v", got)
	}
	l.waitReady(t, "cooper")
}

func TestAPlanThrownAwayIsMadeAgainWithoutAnotherKick(t *testing.T) {
	r := newPlanRig(t)
	l, w := r.startNote()
	r.judge.during = func(planCall) {
		r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): edited by hand"})
	}

	r.fire(w)
	r.fireUntilCalled(l)
	r.fireUntilCalled(l)

	l.waitReady(t, "bosun")
}

func TestAPlanThatCannotBeSavedIsTriedAgainAfterAMinute(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop this writer")
	}
	r := newPlanRig(t)
	l, w := r.startNote()
	dir := filepath.Join(r.home, "inbox", inbox.AdmiralSession)
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })
	// The loop is inside the pass that makes the call, so every wait queued now is older than the failed save.
	r.judge.during = func(planCall) {
		for len(r.clock.waits) > 0 {
			<-r.clock.waits
		}
		if err := testexe.ChmodDir(dir, 0o500); err != nil {
			t.Error(err)
		}
	}
	waitAfterTheFailure := func() armed {
		t.Helper()
		select {
		case w := <-r.clock.waits:
			if w.d != time.Minute {
				t.Fatalf("wait after a failed save = %v, want 1m", w.d)
			}
			return w
		case <-l.called:
			t.Fatal("the plan was made again before the wait")
			return armed{}
		}
	}

	// An older wait is queued when the call starts, as a disk event can leave one.
	l.s.KickCrewCheck()
	r.clock.waits <- <-r.clock.waits
	r.clock.advance(w.d)
	l.s.KickCrewCheck()
	<-l.called

	// A kick before the minute is up must not plan again.
	l.s.KickCrewCheck()
	waitAfterTheFailure()
	retry := waitAfterTheFailure()
	if len(l.called) != 0 {
		t.Fatal("the plan was made again before the wait")
	}
	if err := testexe.ChmodDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.fire(retry)

	r.fireUntilCalled(l)
	l.waitReady(t, "bosun")
}

// Nothing reads the item here: the page is already open and waits to be told.
func TestAHandEditIsPlannedWithNothingReadingTheItem(t *testing.T) {
	r := newPlanRig(t)
	l, w := r.startNote()
	r.fire(w)
	r.fireUntilCalled(l)
	l.waitReady(t, "bosun")

	r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): edited by hand"})

	r.fireUntilCalled(l)
}

// tidyItem is an open item whose only scope is a planned tidy of bosun's two saved notes.
func (r *planRig) tidyItem() string {
	r.t.Helper()
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): tar the hull"})
	code, id := r.tidy()
	if code != 200 || id == "" {
		r.t.Fatalf("tidy = %d %q", code, id)
	}
	return id
}

func TestAcceptingCarriesATidyStillWorkingToTheNextItem(t *testing.T) {
	r := newPlanRig(t)
	r.propose(proposed("cooper", "", "tests need tmux"))
	r.quiet()
	id := r.tidyItem()
	it := r.view()

	r.mustAccept(id, plansOf(it.scope(t, "cooper", "")), nil)

	next := r.open()
	if next.ID == id || !scopeOf(t, next, "bosun", "").Tidy {
		t.Fatalf("next item = %+v, want the tidy on a new one", next)
	}
}

func TestRemovingAnItemDismissesItsTidies(t *testing.T) {
	r := newPlanRig(t)
	id := r.tidyItem()

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}

	r.s.Refresh()
	for _, it := range getInbox(t, r.srv.URL) {
		if it.ID != id {
			t.Fatalf("an item came back: %+v", it)
		}
	}
}

func (r *planRig) overflowNotes() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(r.home, "crew-overflow", "work.json"))
	if err != nil {
		return out
	}
	var st struct{ Overflow []planNote }
	if err := json.Unmarshal(b, &st); err != nil {
		r.t.Fatal(err)
	}
	for _, n := range st.Overflow {
		out[n.ID] = n.Note
	}
	return out
}

func (r *planRig) moreWaiting() int {
	r.t.Helper()
	r.s.Refresh()
	for _, it := range r.s.List() {
		if _, err := os.Stat(answerFile(r.home, it.ID)); err == nil {
			continue
		}
		b, err := json.Marshal(it)
		if err != nil {
			r.t.Fatal(err)
		}
		var p struct {
			CrewNotes struct {
				MoreWaiting int `json:"more_waiting"`
			} `json:"crew_notes"`
		}
		if err := json.Unmarshal(b, &p); err != nil {
			r.t.Fatal(err)
		}
		return p.CrewNotes.MoreWaiting
	}
	return 0
}

// bulkSource makes a row heavy without making its plan heavy. One long run id parses far faster than thousands of runs.
func bulkSource(run string, size int) map[string]any {
	return source(run+strings.Repeat("r", size), "Saltpaw", "2026-11-10")
}

func heavyNote(id, member, text string, sources ...map[string]any) map[string]any {
	n := crewNote(id, member, "fleet", "", text, nil)
	n["status"], n["sources"] = "processing", sources
	return n
}

// all is every proposal of the open item and of the overflow, by id.
func (r *planRig) all() map[string]string {
	out := r.overflowNotes()
	for _, n := range r.open().CrewNotes.Notes {
		out[n.ID] = n.Note
	}
	return out
}

func TestAMigratedItemPastTheRoomRuleKeepsEveryProposal(t *testing.T) {
	r := newPlanRig(t)
	want := map[string]string{}
	var notes []map[string]any
	for i := 1; i <= 40; i++ {
		id, text := fmt.Sprintf("n%d", i), fmt.Sprintf("fact %d about the hull", i)
		want[id] = text
		notes = append(notes, heavyNote(id, "bosun", text, bulkSource("r"+id, 24<<10)))
	}
	id := r.seedFleetItem(notes...)
	if size := len(r.itemBytes(id)); size < readCap*3/4 || size > readCap {
		t.Fatalf("seeded item is %d bytes", size)
	}

	r.migrate()
	r.check()

	it := r.open()
	if got := r.all(); len(got) != len(want) {
		t.Fatalf("proposals = %d, want %d", len(got), len(want))
	}
	if got := r.all(); !maps.Equal(got, want) {
		t.Fatalf("proposals = %v, want %v", got, want)
	}
	r.wantState("bosun", "", "ready")
	waiting := r.overflowNotes()
	if len(waiting) == 0 || r.moreWaiting() != len(waiting) {
		t.Fatalf("more_waiting = %d, overflow = %d", r.moreWaiting(), len(waiting))
	}

	if code, body := r.postJSON("/api/inbox/_admiral/"+it.ID+"/remove", nil); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	next := r.open()
	if len(next.CrewNotes.Notes) != len(waiting) {
		t.Fatalf("next item holds %d, want the %d that waited", len(next.CrewNotes.Notes), len(waiting))
	}
	for _, n := range next.CrewNotes.Notes {
		if waiting[n.ID] != n.Note {
			t.Fatalf("%s = %q, waited as %q", n.ID, n.Note, waiting[n.ID])
		}
	}
}

func scopeRow(member string) map[string]any {
	return map[string]any{"id": idHash(member, "fleet", ""), "member": member, "role": "implementer", "scope": "fleet",
		"state": "working", "limit": 30, "changes": []any{}}
}

// nearlyFull seeds an open item about short bytes under the read cap: one heavy row of bosun's, then cooper's notes.
func (r *planRig) nearlyFull(short int, cooper ...string) string {
	r.t.Helper()
	const opened = "2026-11-10T10:00:00.000000001Z"
	id := "crew-notes-" + idHash("work", opened)
	build := func(padding int) ([]byte, map[string]any) {
		notes := []map[string]any{heavyNote("n1", "bosun", "the deck is oak", bulkSource("a", padding))}
		for i, text := range cooper {
			notes = append(notes, heavyNote(fmt.Sprintf("n%d", i+2), "cooper", text, source("c", "Brine", "2026-11-10")))
		}
		item := crewNotesItem(id, "work", "Opener", notes)
		o := item["crew_notes"].(map[string]any)
		o["opened"], o["scopes"] = opened, []any{scopeRow("bosun"), scopeRow("cooper")}
		if len(cooper) == 0 {
			o["scopes"] = []any{scopeRow("bosun")}
		}
		b, err := json.Marshal(item)
		if err != nil {
			r.t.Fatal(err)
		}
		return b, item
	}
	bare, _ := build(0)
	b, item := build(readCap - short - len(bare))
	r.seed(item)
	// Written compact, as Admiral writes it, so its size is the size Admiral sees.
	if err := os.WriteFile(itemFile(r.home, id), b, 0o600); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func TestAPlanWithNoRoomSendsItsScopeToTheOverflowWithoutBouncing(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", []string{savedFact})
	r.fillScope("cooper", "", []string{savedFact})
	var cooper []string
	for i := range 25 {
		cooper = append(cooper, fmt.Sprintf("cask %d %s", i, strings.Repeat("x", 250)))
	}
	id := r.nearlyFull(6<<10, cooper...)

	r.check()
	r.check()

	it := r.open()
	if calls := slices.Compact(r.judge.made()); !slices.Equal(calls, []string{"bosun/fleet", "cooper/fleet"}) {
		t.Fatalf("model calls = %v, want one for each scope", calls)
	}
	if len(it.CrewNotes.Scopes) != 1 || it.CrewNotes.Scopes[0].Member != "bosun" || it.CrewNotes.Scopes[0].State != "ready" {
		t.Fatalf("scopes = %+v, want bosun's alone, ready", it.CrewNotes.Scopes)
	}
	if got := r.overflowNotes(); len(got) != len(cooper) || got["n2"] != cooper[0] || r.moreWaiting() != len(cooper) {
		t.Fatalf("overflow = %d, want cooper's %d", len(got), len(cooper))
	}
	if size := len(r.itemBytes(id)); size > readCap {
		t.Fatalf("item is %d bytes", size)
	}
}

func TestTheOnlyScopeWithNoRoomForItsPlanFailsAndSaysWhy(t *testing.T) {
	for name, c := range map[string]struct {
		short     int
		onTheItem bool
	}{"kept on the item": {400, true}, "with no room for the failure either": {20, false}} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			id := r.nearlyFull(c.short)
			r.judge.reply = func(planCall) (judge.Reply, error) {
				return judge.Reply{Fields: map[string]any{"leave_out": []any{}, "keep": []any{map[string]any{
					"from": []any{"p1"}, "note": strings.Repeat("oak ", 70), "replaces": false, "reason": "new"}}}}, nil
			}

			r.check()
			r.check()

			if got := strings.Contains(r.itemBytes(id), "too many to plan"); got != c.onTheItem {
				t.Fatalf("the failure is on the item = %v, want %v", got, c.onTheItem)
			}
			s := r.wantState("bosun", "", "failed")
			if s.Error != "These notes are too many to plan together. Remove some saved notes on the Crew page, then Retry." {
				t.Errorf("error = %q", s.Error)
			}
			if got := r.judge.made(); len(got) != 1 {
				t.Errorf("model calls = %v, want 1", got)
			}
			if s.Cause != "too_big" || s.Tries != 0 || s.RetryAt != nil {
				t.Errorf("cause %q tries %d retry_at %v, want too_big and no automatic try", s.Cause, s.Tries, s.RetryAt)
			}
			if got := r.calls(24 * time.Hour); len(got) != 0 {
				t.Errorf("model calls a day later = %v, want none", got)
			}
		})
	}
}

func TestRepeatsFromLaterRunsNeverTakeAnItemPastTheReadCap(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	// Each repeat adds about 70 bytes to one row, so the eight of them would pass the cap if it took their sources.
	id := r.nearlyFull(200)

	for range 8 {
		r.propose(proposed("bosun", "", "the deck is oak"), proposed("bosun", "", "tests need tmux"))
	}

	if size := len(r.itemBytes(id)); size > readCap {
		t.Fatalf("item is %d bytes", size)
	}
	got := r.all()
	if r.open().ID != id || len(got) != 2 || got["n1"] != "the deck is oak" || got["n2"] != "tests need tmux" {
		t.Fatalf("proposals = %v", got)
	}
}

func (r *planRig) writeOverflow(s string) {
	r.t.Helper()
	dir := filepath.Join(r.home, "crew-overflow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work.json"), []byte(s), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestARunLeavesWhatWaitsForRoomWhereItIs(t *testing.T) {
	r := newPlanRig(t)
	r.seedFleetItem(fleetNote("n1", "the deck is oak", "processing", source("a", "Saltpaw", "2026-11-10")))
	r.writeOverflow(`{"last_id":2,"overflow":[{"id":"n2","member":"bosun","role":"implementer","scope":"fleet","note":"tar the hull","sources":[{"run":"b","ship":"Brine","run_date":"2026-11-10"}]}]}`)

	r.propose(proposed("bosun", "", "tests need tmux"))

	if got := r.open().texts(); len(got) != 2 || r.moreWaiting() != 1 {
		t.Fatalf("item = %v, more_waiting = %d, want the waiting note left out", got, r.moreWaiting())
	}
}

func TestStartingOpensAnItemForNotesThatWereWaiting(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.writeOverflow(`{"last_id":2,"overflow":[{"id":"n2","member":"bosun","role":"implementer","scope":"fleet","note":"tar the hull","sources":[{"run":"b","ship":"Brine","run_date":"2026-11-10"}]}]}`)

	l := r.loop()

	if got := <-l.called; got != "bosun" {
		t.Fatalf("model call for %q", got)
	}
	l.waitReady(t, "bosun")
}

func TestOneFleetsFailedDrainDoesNotDrainAnother(t *testing.T) {
	r := newPlanRig(t)
	r.seedFleetItem(fleetNote("n1", "the deck is oak", "processing", source("a", "Saltpaw", "2026-11-10")))
	r.writeOverflow(`{"last_id":2,"overflow":[{"id":"n2","member":"bosun","role":"implementer","scope":"fleet","note":"tar the hull","sources":[{"run":"b","ship":"Brine","run_date":"2026-11-10"}]}]}`)
	// A directory where a fleet's file should be fails every drain of that fleet.
	if err := os.MkdirAll(filepath.Join(r.home, "crew-overflow", "other.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	l := r.loop()

	retry := <-r.clock.waits
	for retry.d != time.Minute {
		r.fire(retry)
		retry = <-r.clock.waits
	}
	// A pass of our own: a wait read here could be one armed before the minute was up.
	r.clock.advance(retry.d)
	l.s.CheckCrewQueue(context.Background())

	if got := r.moreWaiting(); got != 1 {
		t.Fatalf("more_waiting = %d, want the waiting note left out", got)
	}
}

func TestAnUnreadableOverflowFileIsSetAsideAndRunsStillMerge(t *testing.T) {
	r := newPlanRig(t)
	id := r.seedFleetItem(fleetNote("n4", "the deck is oak", "processing", source("a", "Saltpaw", "2026-11-10")))
	r.writeOverflow("{broken")

	r.propose(proposed("bosun", "", "tests need tmux"))

	if got := r.open(); got.ID != id || got.noteID(t, "tests need tmux") != "n5" {
		t.Fatalf("item = %+v, want the new note as n5", got)
	}
	aside, _ := filepath.Glob(filepath.Join(r.home, "crew-overflow", "work.json.broken*"))
	if len(aside) != 1 {
		t.Fatalf("set aside = %v", aside)
	}
	if b, err := os.ReadFile(aside[0]); err != nil || string(b) != "{broken" {
		t.Fatalf("set aside file = %q %v", b, err)
	}
}

func TestMigrationKeepsAnOldItemsIDsFromBeingGivenOutAgain(t *testing.T) {
	r := newPlanRig(t)
	id := r.seedFleetItem(fleetNote("n1", "the deck is oak", "processing", source("a", "Saltpaw", "2026-11-10")),
		fleetNote("n2", "tar the hull", "processing", source("a", "Saltpaw", "2026-11-10")))
	r.migrate()

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	for _, it := range getInbox(t, r.srv.URL) {
		if _, err := os.Stat(answerFile(r.home, it.ID)); err != nil {
			if code, body := r.postJSON("/api/inbox/_admiral/"+it.ID+"/remove", map[string]any{}); code != 200 {
				t.Fatalf("remove = %d %v", code, body)
			}
		}
	}
	r.check()
	r.propose(proposed("bosun", "", "tests need tmux"))

	if got := r.open().noteID(t, "tests need tmux"); got == "n1" || got == "n2" {
		t.Fatalf("id = %s, given out before", got)
	}
}

func TestMigrationGivesEveryNotesScopeToAnItemThatHasOne(t *testing.T) {
	r := newPlanRig(t)
	const opened = "2026-11-10T10:00:00.000000001Z"
	item := crewNotesItem("crew-notes-"+idHash("work", opened), "work", "Opener", []map[string]any{
		heavyNote("n1", "bosun", "the deck is oak", source("a", "Saltpaw", "2026-11-10")),
		heavyNote("n2", "cooper", "tar the hull", source("a", "Saltpaw", "2026-11-10")),
	})
	o := item["crew_notes"].(map[string]any)
	o["opened"], o["scopes"] = opened, []any{scopeRow("bosun")}
	r.seed(item)

	r.migrate()

	it := r.open()
	if len(it.CrewNotes.Scopes) != 2 {
		t.Fatalf("scopes = %+v, want one for each member", it.CrewNotes.Scopes)
	}
}

func TestOneRepoSpelledTwoWaysIsOneScope(t *testing.T) {
	r := newPlanRig(t)
	repoNote := func(repo, text string) map[string]any {
		n := proposed("bosun", "", text)
		n["scope"], n["repo"] = "repo", repo
		return n
	}
	r.propose(repoNote("Acme/Widget", "the deck is oak"))
	r.propose(repoNote("acme/widget", "tar the hull"))

	if it := r.open(); len(it.CrewNotes.Scopes) != 1 || it.CrewNotes.Scopes[0].Repo != "Acme/Widget" {
		t.Fatalf("scopes = %+v, want one", it.CrewNotes.Scopes)
	}
}

func TestARepoNoteTakesTheSpellingOfTheSavedFile(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "Acme/Widget", []string{savedFact})
	n := proposed("bosun", "", "tar the hull")
	n["scope"], n["repo"] = "repo", "acme/widget"

	r.propose(n)

	if it := r.open(); len(it.CrewNotes.Scopes) != 1 || it.CrewNotes.Scopes[0].Repo != "Acme/Widget" {
		t.Fatalf("scopes = %+v, want the saved file's", it.CrewNotes.Scopes)
	}
}

func TestASkipThatNamesNoSavedNoteStaysASkip(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{"keep": []any{}, "leave_out": []any{
			map[string]any{"from": []any{"p1"}, "covered_by": "", "reason": "not worth keeping"}}}}, nil
	}
	r.propose(proposed("bosun", "", "the deck is oak"))

	r.quiet()

	it := r.open()
	if s := scopeOf(t, it, "bosun", ""); s.State != "ready" || len(s.Changes) != 1 || s.Changes[0].Action != "skip" {
		t.Fatalf("scope = %+v, want one skip", s)
	}
}

func TestAFinishedTidyIsNoLongerOneNorIsItWhenANewNoteReopensTheScope(t *testing.T) {
	r := newPlanRig(t)
	id := r.tidyItem()
	r.check()
	if s := r.wantState("bosun", "", "ready"); s.Tidy {
		t.Errorf("a planned tidy still serves tidy")
	}

	r.propose(proposed("bosun", "", "tests need tmux"))

	if s := r.wantState("bosun", "", "working"); s.Tidy {
		t.Errorf("item %s: a new note brought the tidy back", id)
	}
}

func TestAcceptingAnotherScopeKeepsAPlannedTidy(t *testing.T) {
	r := newPlanRig(t)
	r.propose(proposed("cooper", "", "tests need tmux"))
	r.quiet()
	id := r.tidyItem()
	r.check()
	it := r.view()

	r.mustAccept(id, plansOf(it.scope(t, "cooper", "")), nil)

	next := r.open()
	if next.ID == id || scopeOf(t, next, "bosun", "").State != "ready" {
		t.Fatalf("next item = %+v, want the planned tidy on a new one", next)
	}
}

func TestANewNoteDoesNotBringTheWaitingPartBackOntoTheItem(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	var texts []string
	for i := range 20 {
		texts = append(texts, fmt.Sprintf("cask %02d %s", i, strings.Repeat("x", 140)))
	}
	r.nearlyFullScope(3<<10, texts)
	r.check()
	r.quiet()
	part := r.open().texts()

	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()

	if got := r.open().texts(); len(got) > len(part)+1 || slices.ContainsFunc(texts, func(s string) bool {
		return slices.Contains(got, s) && !slices.Contains(part, s)
	}) {
		t.Errorf("part = %d notes, was %d", len(got), len(part))
	}
	r.wantState("bosun", "", "ready")
}

func TestAPlanLostToAFileEditWaitsTheQuietTimeAgain(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", []string{savedFact})
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.clock.advance(61 * time.Second)
	r.judge.during = func(planCall) {
		r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): edited by hand"})
	}
	planned := func(want int) {
		t.Helper()
		r.check()
		if got := r.judge.made(); len(got) != want {
			t.Fatalf("calls = %v, want %d", got, want)
		}
	}

	planned(1)
	planned(0)
	r.clock.advance(15*time.Second - time.Millisecond)
	planned(0)
	r.clock.advance(time.Millisecond)
	planned(1)
	r.wantState("bosun", "", "ready")
}

func TestAHandEditIsPlannedInANotesDirectoryMadeAfterStart(t *testing.T) {
	for name, repo := range map[string]string{"the fleet's notes": "", "a repo's notes": "acme/widgets"} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			r.propose(proposed("bosun", repo, "tests need tmux"), proposed("bosun", repo, "the map lives in docs"))
			l := r.loop()
			r.fireUntilCalled(l)
			l.waitReady(t, "bosun")

			r.fillScope("bosun", repo, []string{savedFact})

			r.fireUntilCalled(l)
		})
	}
}
