package inbox_test

// Crew note proposals wait in a queue on disk, one per fleet, until a background job labels them.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/server"
)

func runTime(day int) time.Time { return time.Date(2026, 11, day, 9, 0, 0, 0, time.UTC) }

func queueEntry(home, fleet, id string) string {
	return filepath.Join(home, "crew-check", fleet, id+".json")
}

// asPerRunItem makes the fleet's item one written before a fleet had a single open item, so the next run opens another.
func asPerRunItem(t *testing.T, home, id string) {
	t.Helper()
	it := readItem(t, home, id)
	delete(it["crew_notes"].(map[string]any), "opened")
	writeItem(t, filepath.Dir(itemFile(home, id)), id+".json", it)
}

func queued(t *testing.T, home string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, "crew-check", "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func itemFile(home, id string) string {
	return filepath.Join(home, "inbox", inbox.AdmiralSession, id+".json")
}

func answerFile(home, id string) string {
	return filepath.Join(home, "inbox", inbox.AdmiralSession, id+".answer.json")
}

type snapshot struct {
	info os.FileInfo
	body []byte
}

func snap(t *testing.T, path string) snapshot {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot{info, b}
}

func assertUntouched(t *testing.T, path string, was snapshot) {
	t.Helper()
	now := snap(t, path)
	if !os.SameFile(was.info, now.info) || !bytes.Equal(was.body, now.body) {
		t.Errorf("%s was written again:\nwas %s\nnow %s", filepath.Base(path), was.body, now.body)
	}
}

func TestAQueuedRunShowsAsProcessingUntilTheJobLabelsItAndCanThenBeAnswered(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", []string{"- 2026-09-01 (run-old): the build needs make"})
	r.seed(crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine",
		[]map[string]any{crewNote("n1", "bosun", "fleet", "", "tests need tmux", nil)}))
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20),
		proposed("bosun", "", "The build needs make."),
		proposed("bosun", "", "Tests need tmux."),
		proposed("bosun", "", "nothing like it"),
	)
	served := func() map[string]any {
		for _, it := range listed(t, r.s) {
			if it["id"] == id {
				return it
			}
		}
		t.Fatalf("%s is not listed", id)
		return nil
	}
	wantChecks(t, served(), map[string]map[string]any{
		"bosun||The build needs make.": processing,
		"bosun||Tests need tmux.":      processing,
		"bosun||nothing like it":       processing,
	})
	if want := []string{queueEntry(r.home, "work", id)}; !reflect.DeepEqual(queued(t, r.home), want) {
		t.Errorf("queue = %v, want %v", queued(t, r.home), want)
	}

	r.s.CheckCrewQueue(context.Background())

	wantChecks(t, served(), map[string]map[string]any{
		"bosun||The build needs make.": covered("2026-09-01 (run-old): the build needs make"),
		"bosun||Tests need tmux.":      duplicate("crew-notes-aaaaaaaaaaaaaaaa", "tests need tmux"),
		"bosun||nothing like it":       unlabeled,
	})
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue after the job = %v, want it empty", got)
	}
	drop := map[string]any{"decision": "drop"}
	if code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{"n1": drop, "n2": drop, "n3": drop}}); code != 200 {
		t.Errorf("answering a checked item = %d %v", code, body)
	}
}

func TestOfTwoQueuedRunsOnlyTheLaterIsADuplicateWhicheverWasQueuedFirst(t *testing.T) {
	for _, c := range []struct {
		name     string
		days     [2]int
		earliest int
	}{
		{"queued in run order", [2]int{20, 21}, 0},
		{"queued against run order", [2]int{21, 20}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCrewRig(t)
			var ids [2]string
			_, ids[0] = queueRun(t, r, "Saltpaw", "saltpaw", runTime(c.days[0]), proposed("bosun", "", "the build needs make"))
			asPerRunItem(t, r.home, ids[0])
			_, ids[1] = queueRun(t, r, "Brine", "brine", runTime(c.days[1]), proposed("bosun", "", "the build needs make"))

			r.s.CheckCrewQueue(context.Background())

			first, later := ids[c.earliest], ids[1-c.earliest]
			wantChecks(t, readItem(t, r.home, first), map[string]map[string]any{"bosun||the build needs make": unlabeled})
			wantChecks(t, readItem(t, r.home, later), map[string]map[string]any{"bosun||the build needs make": duplicate(first, "the build needs make")})
		})
	}
}

func TestAWaitingItemNewerThanTheRunNeverMakesItsProposalADuplicate(t *testing.T) {
	r := newCrewRig(t)
	older := crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the older fact", nil)})
	newer := crewNotesItem("crew-notes-bbbbbbbbbbbbbbbb", "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the newer fact", nil)})
	newer["created"] = "2026-11-25T09:00:00Z"
	r.seed(older)
	r.seed(newer)
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the older fact"), proposed("bosun", "", "the newer fact"))

	r.s.CheckCrewQueue(context.Background())

	wantChecks(t, readItem(t, r.home, id), map[string]map[string]any{
		"bosun||the older fact": duplicate("crew-notes-aaaaaaaaaaaaaaaa", "the older fact"),
		"bosun||the newer fact": unlabeled,
	})
}

func TestEachFleetsQueueIsWorkedOldestRunFirstAndComparedOnlyWithItself(t *testing.T) {
	r := newCrewRig(t)
	judged, fleet := map[string][]string{}, ""
	r.s.Choose = func(key string) (judge.Choice, error) { fleet = key; return judge.Choice{Name: "claude"}, nil }
	r.s.Judge = func(_ context.Context, _ judge.Choice, c judge.Call) (judge.Reply, error) {
		// The proposal only one run makes says which run the call is for.
		for text := range candidates(t, c.Prompt)['p'] {
			if session, ok := strings.CutSuffix(text, " alone saw this"); ok {
				judged[fleet] = append(judged[fleet], session)
			}
		}
		return judge.Reply{}, &judge.Failure{Kind: judge.KindError, Detail: "no labels"}
	}
	queue := func(fleet, session string, day int) string {
		run := crewRun(r.home)
		run.FleetKey, run.Session = fleet, session
		run.Fleets = func(key string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{Key: key, Name: key}, true }
		run.Now = func() time.Time { return runTime(day) }
		// The second proposal matches nothing, so every run has something left to judge.
		_, id := queueCrewRun(t, run, proposed("bosun", "", "the build needs make"), proposed("bosun", "", session+" alone saw this"))
		return id
	}
	work1, play1 := queue("work", "saltpaw", 20), queue("play", "brine", 21)
	asPerRunItem(t, r.home, work1)
	asPerRunItem(t, r.home, play1)
	work2, play2 := queue("work", "kelp", 22), queue("play", "reef", 23)

	r.s.CheckCrewQueue(context.Background())

	for _, c := range []struct {
		fleet, first, second string
		sessions             [2]string
	}{{"work", work1, work2, [2]string{"saltpaw", "kelp"}}, {"play", play1, play2, [2]string{"brine", "reef"}}} {
		if want := c.sessions[:]; !slices.Equal(judged[c.fleet], want) {
			t.Errorf("%s was worked as %v, want %v", c.fleet, judged[c.fleet], want)
		}
		wantChecks(t, readItem(t, r.home, c.first), map[string]map[string]any{
			"bosun||the build needs make":                 unlabeled,
			"bosun||" + c.sessions[0] + " alone saw this": unlabeled,
		})
		wantChecks(t, readItem(t, r.home, c.second), map[string]map[string]any{
			"bosun||the build needs make":                 duplicate(c.first, "the build needs make"),
			"bosun||" + c.sessions[1] + " alone saw this": unlabeled,
		})
	}
}

// withoutLabels is the item less what the job may change.
func withoutLabels(t *testing.T, it map[string]any) map[string]any {
	t.Helper()
	for _, n := range notesIn(t, it, "crew_notes") {
		delete(n, "check")
		delete(n, "check_ref")
		delete(n, "check_item")
		delete(n, "status")
	}
	delete(it["crew_notes"].(map[string]any), "over_cap")
	return it
}

func TestTheJobReplacesTheItemChangingOnlyItsLabelsAndCapFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("saving over a file a reader has open fails on Windows")
	}
	r := newCrewRig(t)
	r.fillScope("bosun", "", fullScope(30))
	was, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "one more than thirty"))
	before := snap(t, itemFile(r.home, id))
	reader, err := os.Open(itemFile(r.home, id))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	r.s.CheckCrewQueue(context.Background())

	now := readItem(t, r.home, id)
	if got := overCap(now); !reflect.DeepEqual(got, []string{"bosun|fleet|"}) {
		t.Errorf("over_cap = %v, want the full scope", got)
	}
	if got := withoutLabels(t, now); !reflect.DeepEqual(got, withoutLabels(t, was)) {
		t.Errorf("the job changed more than labels:\nwas %v\nnow %v", was, got)
	}
	// A reader that already had the file open must never see it half written.
	if b, err := io.ReadAll(reader); err != nil || !bytes.Equal(b, before.body) {
		t.Errorf("the open item changed under its reader: %v %s", err, b)
	}
}

// answers are the two ways an engineer closes a crew notes item.
var answers = []struct {
	name   string
	answer func(r *crewRig, id string) (int, map[string]any)
}{
	{"answered", func(r *crewRig, id string) (int, map[string]any) {
		return r.answerNotes(id, map[string]any{"notes": map[string]any{}})
	}},
	{"removed", func(r *crewRig, id string) (int, map[string]any) {
		return r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{})
	}},
}

func TestAnItemClosedBeforeTheJobReachesItIsLeftAlone(t *testing.T) {
	for _, c := range answers {
		t.Run(c.name, func(t *testing.T) {
			r := newCrewRig(t)
			_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
			if code, body := c.answer(r, id); code != 200 {
				t.Fatalf("closing a processing item = %d %v", code, body)
			}
			item, answer := snap(t, itemFile(r.home, id)), snap(t, answerFile(r.home, id))

			r.s.CheckCrewQueue(context.Background())

			assertUntouched(t, itemFile(r.home, id), item)
			assertUntouched(t, answerFile(r.home, id), answer)
			if got := queued(t, r.home); len(got) != 0 {
				t.Errorf("queue = %v, want the closed run dropped", got)
			}
		})
	}
}

func TestAnItemClosedWhileTheJobIsCheckingItIsAcceptedAtOnceAndStands(t *testing.T) {
	for _, c := range answers {
		t.Run(c.name, func(t *testing.T) {
			r := newCrewRig(t)
			_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
			var item, answer snapshot
			closes := 0
			withJudge(r, func(context.Context, judge.Call) (judge.Reply, error) {
				closes++
				if code, body := c.answer(r, id); code != 200 {
					t.Errorf("closing an item mid-check = %d %v", code, body)
				} else {
					item, answer = snap(t, itemFile(r.home, id)), snap(t, answerFile(r.home, id))
				}
				return judge.Reply{Fields: labels()}, nil
			})

			r.s.CheckCrewQueue(context.Background())

			if closes != 1 || answer.info == nil {
				t.Fatalf("the item was not closed mid-check: judged %d times", closes)
			}
			assertUntouched(t, itemFile(r.home, id), item)
			assertUntouched(t, answerFile(r.home, id), answer)
			// What was still processing moved to a new item, which is queued for the next pass.
			next, nextID := openItemOf(t, r.home, "work")
			wantChecks(t, next, map[string]map[string]any{"bosun||the build needs make": processing})
			if got := rowsByNote(t, next)["the build needs make"]["status"]; nextID == id || got != "processing" {
				t.Errorf("carried row on %s has status %v, want processing on a new item", nextID, got)
			}
			if got, want := queued(t, r.home), []string{queueEntry(r.home, "work", nextID)}; !slices.Equal(got, want) {
				t.Errorf("queue = %v, want %v", got, want)
			}
		})
	}
}

func TestLabelsThatWouldTakeAnItemPastTheCapLeaveItsNewRowsNotCheckedForGood(t *testing.T) {
	r := newCrewRig(t)
	long, other := strings.Repeat("a", 280), strings.Repeat("b", 280)
	r.fillScope("bosun", "", []string{"- 2026-09-01 (run-old): " + long, "- 2026-09-01 (run-old): " + other})
	judged := withJudge(r, func(context.Context, judge.Call) (judge.Reply, error) {
		return judge.Reply{Fields: labels()}, nil
	})
	it, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20),
		proposed("bosun", "", long), proposed("bosun", "", other), proposed("bosun", "", "nothing like it"))
	// A filler row leaves less room than the two saved lines the check would name.
	obj := it["crew_notes"].(map[string]any)
	filler := crewNote("n9", "bosun", "fleet", "", "", nil)
	filler["check"], filler["status"] = "new", "checked"
	obj["notes"] = append(obj["notes"].([]any), filler)
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	padding := strings.Repeat("x", inbox.MaxItem-len(b)-200)
	filler["note"] = padding
	r.seed(it)

	r.s.CheckCrewQueue(context.Background())
	r.s.CheckCrewQueue(context.Background())

	if len(judged.calls) != 1 {
		t.Errorf("judged %d times, want once", len(judged.calls))
	}
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue = %v, want it empty", got)
	}
	wantChecks(t, readItem(t, r.home, id), map[string]map[string]any{
		"bosun||" + long:         unlabeled,
		"bosun||" + other:        unlabeled,
		"bosun||nothing like it": unlabeled,
		"bosun||" + padding:      {"check": "new"},
	})
	drop := map[string]any{"decision": "drop"}
	if code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{"n1": drop, "n2": drop, "n3": drop, "n9": drop}}); code != 200 {
		t.Errorf("answer = %d %v, want every row decidable", code, body)
	}
}

func TestARunWrittenAgainAfterItsCheckStaysAsTheJobLeftIt(t *testing.T) {
	r := newCrewRig(t)
	_, id := writeRun(t, r, "Saltpaw", "saltpaw", proposed("bosun", "", "the build needs make"))
	checked := snap(t, itemFile(r.home, id))
	run := crewRun(r.home)
	if err := inbox.WriteCrewItems(run, reportOf(map[string]any{"notes": []any{proposed("bosun", "", "the build needs make")}})); err != nil {
		t.Fatal(err)
	}

	r.s.CheckCrewQueue(context.Background())

	assertUntouched(t, itemFile(r.home, id), checked)
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue = %v, want it empty", got)
	}
}

// Admiral can stop after the item is rewritten and before the run leaves the queue.
func TestARunStillQueuedAfterItsItemWasRewrittenIsNotWrittenTwice(t *testing.T) {
	r := newCrewRig(t)
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
	entry := snap(t, queueEntry(r.home, "work", id))
	r.s.CheckCrewQueue(context.Background())
	checked := snap(t, itemFile(r.home, id))
	if err := os.MkdirAll(filepath.Dir(queueEntry(r.home, "work", id)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(queueEntry(r.home, "work", id), entry.body, 0o600); err != nil {
		t.Fatal(err)
	}

	r.s.CheckCrewQueue(context.Background())

	assertUntouched(t, itemFile(r.home, id), checked)
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue = %v, want it empty", got)
	}
}

// Admiral can also stop after a run is queued and before its item is written.
func TestAQueuedRunWithNoItemIsDroppedWithoutWritingOne(t *testing.T) {
	r := newCrewRig(t)
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
	if err := os.Remove(itemFile(r.home, id)); err != nil {
		t.Fatal(err)
	}

	r.s.CheckCrewQueue(context.Background())

	if items := crewItems(t, r.home)["crew_notes"]; len(items) != 0 {
		t.Errorf("items = %v, want none", items)
	}
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue = %v, want it empty", got)
	}
}

func TestAnUnreadableQueueEntryDoesNotHoldUpTheOtherRuns(t *testing.T) {
	r := newCrewRig(t)
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
	if err := os.WriteFile(queueEntry(r.home, "work", "crew-notes-0000000000000000"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.s.CheckCrewQueue(context.Background())

	wantChecks(t, readItem(t, r.home, id), map[string]map[string]any{"bosun||the build needs make": unlabeled})
}

func TestARunThatCannotBeQueuedLeavesNoProposalProcessing(t *testing.T) {
	r := newCrewRig(t)
	if err := os.WriteFile(filepath.Join(r.home, "crew-check"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := inbox.WriteCrewItems(crewRun(r.home), reportOf(map[string]any{"notes": []any{proposed("bosun", "", "the build needs make")}}))

	if err == nil {
		t.Error("an unqueued run was not reported")
	}
	for _, it := range crewItems(t, r.home)["crew_notes"] {
		for key, got := range checks(t, it) {
			if reflect.DeepEqual(got, processing) {
				t.Errorf("note %s is processing with nothing queued to check it", key)
			}
		}
	}
}

// runInbox starts a new service on home, as Admiral does at start, and returns it with a signal per list change.
func runInbox(t *testing.T, home string) (*inbox.Service, <-chan struct{}) {
	t.Helper()
	changes := make(chan struct{}, 1)
	s := &inbox.Service{Home: home, Hub: server.NewHub(), Fleet: workFleet, OnChange: func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, changes
}

func untilChecked(t *testing.T, home, id string, changes <-chan struct{}) map[string]any {
	t.Helper()
	for {
		it := readItem(t, home, id)
		waiting := false
		for _, got := range checks(t, it) {
			waiting = waiting || reflect.DeepEqual(got, processing)
		}
		if !waiting {
			return it
		}
		<-changes
	}
}

func TestRunsStillQueuedAtStartAreCheckedAndEachItemRewrittenOnce(t *testing.T) {
	r := newCrewRig(t)
	_, first := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
	asPerRunItem(t, r.home, first)
	_, second := queueRun(t, r, "Brine", "brine", runTime(21), proposed("bosun", "", "the build needs make"))

	s, changes := runInbox(t, r.home)

	wantChecks(t, untilChecked(t, r.home, first, changes), map[string]map[string]any{"bosun||the build needs make": unlabeled})
	wantChecks(t, untilChecked(t, r.home, second, changes), map[string]map[string]any{"bosun||the build needs make": duplicate(first, "the build needs make")})
	s.CheckCrewQueue(context.Background())
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue = %v, want it empty", got)
	}
	items := []snapshot{snap(t, itemFile(r.home, first)), snap(t, itemFile(r.home, second))}
	again, _ := runInbox(t, r.home)
	again.CheckCrewQueue(context.Background())
	assertUntouched(t, itemFile(r.home, first), items[0])
	assertUntouched(t, itemFile(r.home, second), items[1])
}

func TestAKickedJobChecksARunQueuedWhileAdmiralRuns(t *testing.T) {
	r := newCrewRig(t)
	_, early := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the early fact"))
	s, changes := runInbox(t, r.home)
	untilChecked(t, r.home, early, changes)
	s.CheckCrewQueue(context.Background()) // returns once the start-up pass is over, so only the kick can find the next run
	// Written without a look at the item, so nothing here depends on how soon a pass could find it.
	run := crewRun(r.home)
	run.Ship, run.Session, run.Now = "Brine", "brine", func() time.Time { return runTime(21) }
	if err := inbox.WriteCrewItems(run, reportOf(map[string]any{"notes": []any{proposed("bosun", "", "the late fact")}})); err != nil {
		t.Fatal(err)
	}
	_, late := openItemOf(t, r.home, "work")

	s.KickCrewCheck()

	wantChecks(t, untilChecked(t, r.home, late, changes), map[string]map[string]any{
		"bosun||the early fact": unlabeled,
		"bosun||the late fact":  unlabeled,
	})
}
