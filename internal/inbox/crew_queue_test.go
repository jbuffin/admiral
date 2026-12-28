package inbox_test

// Crew note proposals wait in a queue on disk, one per fleet, until a background job plans them.

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/savefile"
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

// states is the state of each scope of the item.
func states(t *testing.T, it map[string]any) []string {
	t.Helper()
	list, _ := it["crew_notes"].(map[string]any)["scopes"].([]any)
	out := []string{}
	for _, e := range list {
		state, _ := e.(map[string]any)["state"].(string)
		out = append(out, state)
	}
	return out
}

func planned(t *testing.T, it map[string]any) bool {
	t.Helper()
	got := states(t, it)
	return len(got) > 0 && !slices.Contains(got, "working")
}

func TestAQueuedRunShowsAsWorkingUntilTheJobPlansIt(t *testing.T) {
	r := newCrewRig(t)
	_, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "nothing like it"))
	served := func() map[string]any {
		for _, it := range listed(t, r.s) {
			if it["id"] == id {
				return it
			}
		}
		t.Fatalf("%s is not listed", id)
		return nil
	}
	if got := states(t, served()); !reflect.DeepEqual(got, []string{"working"}) {
		t.Errorf("states = %v, want working", got)
	}
	if want := []string{queueEntry(r.home, "work", id)}; !reflect.DeepEqual(queued(t, r.home), want) {
		t.Errorf("queue = %v, want %v", queued(t, r.home), want)
	}

	r.s.CheckCrewQueue(context.Background())

	if got := states(t, served()); !reflect.DeepEqual(got, []string{"ready"}) {
		t.Errorf("states = %v, want ready", got)
	}
	if got := queued(t, r.home); len(got) != 0 {
		t.Errorf("queue after the job = %v, want it empty", got)
	}
}

func TestTheJobReplacesTheItemChangingOnlyItsPlans(t *testing.T) {
	r := newCrewRig(t)
	was, id := queueRun(t, r, "Saltpaw", "saltpaw", runTime(20), proposed("bosun", "", "the build needs make"))
	before := snap(t, itemFile(r.home, id))
	reader, err := savefile.Open(itemFile(r.home, id))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	r.s.CheckCrewQueue(context.Background())

	now := readItem(t, r.home, id)
	delete(now["crew_notes"].(map[string]any), "scopes")
	delete(was["crew_notes"].(map[string]any), "scopes")
	if !reflect.DeepEqual(now, was) {
		t.Errorf("the job changed more than plans:\nwas %v\nnow %v", was, now)
	}
	// A reader that already had the file open must never see it half written.
	if b, err := io.ReadAll(reader); err != nil || !bytes.Equal(b, before.body) {
		t.Errorf("the open item changed under its reader: %v %s", err, b)
	}
}

// answers are the ways an engineer closes an item whose plans are not made.
var answers = []struct {
	name   string
	answer func(r *crewRig, id string) (int, map[string]any)
}{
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

	if it := readItem(t, r.home, id); !planned(t, it) {
		t.Errorf("states = %v, want planned", states(t, it))
	}
}

func TestARunThatCannotBeQueuedWritesNoItem(t *testing.T) {
	r := newCrewRig(t)
	if err := os.WriteFile(filepath.Join(r.home, "crew-check"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := inbox.WriteCrewItems(crewRun(r.home), reportOf(map[string]any{"notes": []any{proposed("bosun", "", "the build needs make")}}))

	if err == nil {
		t.Error("an unqueued run was not reported")
	}
	if items := crewItems(t, r.home)["crew_notes"]; len(items) != 0 {
		t.Errorf("items = %v, want none", items)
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
		if planned(t, it) {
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

	untilChecked(t, r.home, first, changes)
	untilChecked(t, r.home, second, changes)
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

	untilChecked(t, r.home, late, changes)
}
