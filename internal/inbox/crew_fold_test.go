package inbox_test

// Unanswered per-run crew notes items are folded into their fleet's open item and removed.

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

// legacyItem is an item as one run wrote it before fleets had one open item: its id ends in the run's hash.
func legacyItem(run, fleet, ship, date string, notes ...map[string]any) map[string]any {
	if notes == nil {
		notes = []map[string]any{}
	}
	it := crewNotesItem("crew-notes-"+run, fleet, ship, notes)
	it["created"] = date + "T10:00:00Z"
	it["crew_notes"].(map[string]any)["run_date"] = date
	return it
}

func bosunNote(id, text string) map[string]any { return crewNote(id, "bosun", "fleet", "", text, nil) }

func fold(t *testing.T, home string) {
	t.Helper()
	if err := inbox.FoldLegacyCrewNotes(home, workFleet); err != nil {
		t.Fatal(err)
	}
}

func (r *crewRig) itemPath(id string) string {
	return filepath.Join(r.home, "inbox", inbox.AdmiralSession, id+".json")
}

func (r *crewRig) wantGone(items ...map[string]any) {
	r.t.Helper()
	for _, it := range items {
		if _, err := os.Stat(r.itemPath(it["id"].(string))); !os.IsNotExist(err) {
			r.t.Errorf("legacy item %v is still there: %v", it["id"], err)
		}
	}
}

func TestFoldingPutsLegacyItemsOnTheFleetsOpenItemOldestFirstAndRemovesThem(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", []string{"- 2026-09-01 (Earlier): the repo uses go"})
	open := r.seedFleetItem(fleetNote("n1", "the build needs make", "checked", source("run-a", "Opener", "2026-11-10")))
	// The older item has the later id, so name order and age order differ.
	older := crewNote("n1", "bosun", "fleet", "", "tests need tmux", "2026-10-01 (old): tests need nothing")
	older["check"], older["check_item"] = "duplicate", "crew-notes-1111111111111111"
	newer := bosunNote("n1", "tests need tmux")
	newer["role"] = "reviewer"
	first := legacyItem("ffffffffffffffff", "work", "Older", "2026-11-01", older, bosunNote("n2", "the repo uses go"))
	second := legacyItem("1111111111111111", "work", "Newer", "2026-11-05", newer, bosunNote("n2", "the build needs make"))
	r.seed(first)
	r.seed(second)

	fold(t, r.home)
	r.s.CheckCrewQueue(context.Background())

	item, id := openItem(t, r.home)
	if id != open {
		t.Errorf("open item = %s, want the one that was there, %s", id, open)
	}
	rows := rowsByNote(t, item)
	if len(rows) != 3 {
		t.Fatalf("rows = %v, want the three facts once each", rows)
	}
	wantSources(t, rows["tests need tmux"], "ffffffffffffffff|Older|2026-11-01", "1111111111111111|Newer|2026-11-05")
	wantSources(t, rows["the repo uses go"], "ffffffffffffffff|Older|2026-11-01")
	wantSources(t, rows["the build needs make"], "run-a|Opener|2026-11-10", "1111111111111111|Newer|2026-11-05")
	for text, row := range rows {
		if row["status"] != "checked" || row["check"] == "duplicate" {
			t.Errorf("%s: status %v, check %v, want checked and not a duplicate of a folded item", text, row["status"], row["check"])
		}
	}
	if rows["the repo uses go"]["check"] != "covered" {
		t.Errorf("a folded proposal that is saved = %v, want covered", rows["the repo uses go"])
	}
	if row := rows["tests need tmux"]; row["role"] != "implementer" || row["replaces"] != "2026-10-01 (old): tests need nothing" {
		t.Errorf("row = %v, want the oldest item's role and replaces", row)
	}
	r.wantGone(first, second)
}

func TestFoldingWithNoOpenItemOpensOneFromTheOldestLegacyRun(t *testing.T) {
	r := newCrewRig(t)
	first := legacyItem("ffffffffffffffff", "work", "Older", "2026-11-01", bosunNote("n1", "tests need tmux"))
	second := legacyItem("1111111111111111", "work", "Newer", "2026-11-05", bosunNote("n1", "the build needs make"))
	r.seed(first)
	r.seed(second)

	fold(t, r.home)

	item, id := openItem(t, r.home)
	obj := item["crew_notes"].(map[string]any)
	if id == first["id"] || id == second["id"] || obj["ship"] != "Older" || obj["run_date"] != "2026-11-01" || item["title"] != "Crew notes for Work" {
		t.Errorf("open item = %s %v, want a new one of fleet Work opened by the oldest run", id, item)
	}
	if got := texts(notesIn(t, item, "crew_notes")); !slices.Equal(got, []string{"tests need tmux", "the build needs make"}) {
		t.Errorf("rows = %q, want the oldest item's proposals first", got)
	}
	r.wantGone(first, second)
}

func TestFoldingAgainAfterARemovalWasLostAddsNothing(t *testing.T) {
	r := newCrewRig(t)
	run := idHash("saltpaw", "2026-11-10T09:00:00Z")
	legacy := legacyItem(run, "work", "Saltpaw", "2026-11-10", bosunNote("n1", "tests need tmux"))
	r.seed(legacy)
	fold(t, r.home)
	item, _ := openItem(t, r.home)
	want := item["crew_notes"]

	r.seed(legacy) // as a crash before the removal would leave it
	fold(t, r.home)
	fold(t, r.home)
	// The folded run is the run it was, so its report read again adds nothing either.
	endRun(t, crewRun(r.home), proposed("bosun", "", "tests need tmux"))

	again, _ := openItem(t, r.home)
	if !reflect.DeepEqual(again["crew_notes"], want) {
		t.Errorf("open item = %v, want it unchanged: %v", again["crew_notes"], want)
	}
	r.wantGone(legacy)
}

func TestFoldingLeavesWhatItDoesNotFold(t *testing.T) {
	r := newCrewRig(t)
	gone := legacyItem("aaaaaaaaaaaaaaaa", "gone", "Saltpaw", "2026-11-01", bosunNote("n1", "tests need tmux"))
	answered := legacyItem("bbbbbbbbbbbbbbbb", "work", "Saltpaw", "2026-11-02", bosunNote("n1", "an answered fact"))
	member := crewMemberItem("crew-member-0123456789abcdef", "scout", adHocDefinition, []map[string]any{crewNote("n1", "scout", "fleet", "", "a member fact", nil)})
	work := legacyItem("cccccccccccccccc", "work", "Saltpaw", "2026-11-03", bosunNote("n1", "the build needs make"))
	for _, it := range []map[string]any{gone, answered, member, work} {
		r.seed(it)
	}
	dir := shipDir(t, r.home, inbox.AdmiralSession)
	writeItem(t, dir, answered["id"].(string)+".answer.json", map[string]any{"version": 1, "id": answered["id"]})
	writeItem(t, dir, "crew-notes-dddddddddddddddd.json", []byte("{not json"))
	stay := []string{gone["id"].(string), answered["id"].(string), member["id"].(string), "crew-notes-dddddddddddddddd"}
	before := map[string]string{}
	for _, id := range stay {
		before[id] = r.itemBytes(id)
	}

	fold(t, r.home) // an item that can't be read is not listed, so it is no failure

	for _, id := range stay {
		if b, err := os.ReadFile(r.itemPath(id)); err != nil || string(b) != before[id] {
			t.Errorf("%s was changed or removed: %v", id, err)
		}
	}
	if err := os.Remove(r.itemPath("crew-notes-dddddddddddddddd")); err != nil { // the helpers below read every item
		t.Fatal(err)
	}
	item, _ := openItem(t, r.home)
	if got := texts(notesIn(t, item, "crew_notes")); !slices.Equal(got, []string{"the build needs make"}) {
		t.Errorf("rows = %q, want only the unanswered configured item's", got)
	}
	for _, it := range crewItems(t, r.home)["crew_notes"] {
		if obj := it["crew_notes"].(map[string]any); obj["fleet"] == "gone" && obj["opened"] != nil {
			t.Errorf("an item was opened for the unconfigured fleet: %v", it)
		}
	}
	r.wantGone(work)
}

func TestFoldingRemovesALegacyItemWithNoProposalsAndOpensNothing(t *testing.T) {
	r := newCrewRig(t)
	empty := legacyItem("aaaaaaaaaaaaaaaa", "work", "Saltpaw", "2026-11-01")
	r.seed(empty)

	fold(t, r.home)

	r.wantGone(empty)
	if open := openItems(t, r.home, "work"); len(open) != 0 {
		t.Errorf("open items = %v, want none", open)
	}
}

func TestAFoldPastTheItemCapReturnsTheFailureAndKeepsTheLegacyItem(t *testing.T) {
	r := newCrewRig(t)
	// The open item is just under the 1 MiB read cap, so one more row would take it past.
	r.seedFleetItem(fleetNote("n1", strings.Repeat("a", 1<<20-700), "checked", source("run-a", "Opener", "2026-11-10")))
	legacy := legacyItem("aaaaaaaaaaaaaaaa", "work", "Saltpaw", "2026-11-01", bosunNote("n1", strings.Repeat("b", 300)))
	r.seed(legacy)
	before := r.itemBytes(legacy["id"].(string))

	err := inbox.FoldLegacyCrewNotes(r.home, workFleet)

	if err == nil || !strings.Contains(err.Error(), "past 1048576 bytes") {
		t.Errorf("FoldLegacyCrewNotes = %v, want the item cap reported", err)
	}
	if got := r.itemBytes(legacy["id"].(string)); got != before {
		t.Errorf("legacy item was changed: %s", got)
	}
}

func TestFoldingSkipsARowAReportCouldNotHaveProposed(t *testing.T) {
	r := newCrewRig(t)
	planted := crewNote("n1", "../x", "fleet", "", "a planted fact", nil)
	legacy := legacyItem("aaaaaaaaaaaaaaaa", "work", "Saltpaw", "2026-11-01", planted, bosunNote("n2", "tests need tmux"))
	r.seed(legacy)

	fold(t, r.home)

	item, _ := openItem(t, r.home)
	if got := texts(notesIn(t, item, "crew_notes")); !slices.Equal(got, []string{"tests need tmux"}) {
		t.Errorf("rows = %q, want the planted row left out", got)
	}
	r.wantGone(legacy)
}
