package inbox_test

// A background job checks crew note proposals by text against saved and waiting crew notes, and flags full scopes.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

// writeRun ends one run of ship, has the job check it, and returns the fleet's open crew notes item with its id.
func writeRun(t *testing.T, r *crewRig, ship, session string, notes ...any) (map[string]any, string) {
	t.Helper()
	// Each run is later than the last, so which of two waits on the other never hangs on an id.
	r.runs++
	at := time.Date(2026, 11, 20, 9, r.runs, 0, 0, time.UTC)
	_, id := queueRun(t, r, ship, session, at, notes...)
	r.s.CheckCrewQueue(context.Background())
	return readItem(t, r.home, id), id
}

// queueRun ends a run of ship at at, and asserts its new proposals wait unchecked.
func queueRun(t *testing.T, r *crewRig, ship, session string, at time.Time, notes ...any) (map[string]any, string) {
	t.Helper()
	run := crewRun(r.home)
	run.Ship, run.Session = ship, session
	run.Now = func() time.Time { return at }
	return queueCrewRun(t, run, notes...)
}

func queueCrewRun(t *testing.T, run inbox.CrewRun, notes ...any) (map[string]any, string) {
	t.Helper()
	endRun(t, run, notes...)
	it, id := openItemOf(t, run.Home, run.FleetKey)
	only := []string{src(run.Session, run.Launched, run.Ship, run.RunDate)}
	for _, n := range notesIn(t, it, "crew_notes") {
		if reflect.DeepEqual(sourcesOf(n), only) && (n["check"] != "processing" || n["status"] != "processing") {
			t.Fatalf("note %v before the job: check = %v, status = %v, want processing", n["note"], n["check"], n["status"])
		}
	}
	return it, id
}

func readItem(t *testing.T, home, id string) map[string]any {
	t.Helper()
	for _, it := range crewItems(t, home)["crew_notes"] {
		if it["id"] == id {
			return it
		}
	}
	t.Fatalf("no item %s was written", id)
	return nil
}

func proposed(member, repo, text string) map[string]any {
	scope := "fleet"
	if repo != "" {
		scope = "repo"
	}
	return noteOf(member, "implementer", scope, repo, text, nil, false)
}

// checks is each note's label and reference by "member|repo|text".
func checks(t *testing.T, it map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, n := range notesIn(t, it, "crew_notes") {
		repo, _ := n["repo"].(string)
		got := map[string]any{}
		for _, k := range []string{"check", "check_ref", "check_item"} {
			if v, ok := n[k]; ok {
				got[k] = v
			}
		}
		out[fmt.Sprintf("%s|%s|%s", n["member"], repo, n["note"])] = got
	}
	return out
}

func wantChecks(t *testing.T, it map[string]any, want map[string]map[string]any) {
	t.Helper()
	got := checks(t, it)
	if len(got) != len(want) {
		t.Errorf("notes = %v, want %d of them", got, len(want))
	}
	for key, w := range want {
		if !reflect.DeepEqual(got[key], w) {
			t.Errorf("note %s: check = %v, want %v", key, got[key], w)
		}
	}
}

func covered(line string) map[string]any {
	return map[string]any{"check": "covered", "check_ref": line}
}

func duplicate(item, text string) map[string]any {
	return map[string]any{"check": "duplicate", "check_ref": text, "check_item": item}
}

var (
	processing = map[string]any{"check": "processing"}
	unlabeled  = map[string]any{"check": "not_checked"}
)

func TestAProposalASavedCrewNoteAlreadySaysIsLabeledCovered(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", []string{
		"# notes",
		"- 2026-09-01 (run-old): The build needs make",
		"- 2026-09-02 (run-old): Tests   need tmux.",
		"- 2026-09-03 (run-old): the logs are in /var/log",
	})
	r.fillScope("cooper", "", []string{"- a line with no stamp is not a note"})
	r.fillScope("lookout", "acme/widgets", []string{"- 2026-09-04 (run-old): The map lives in docs!"})

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "the BUILD needs make"),
		proposed("bosun", "", "tests need  tmux"),
		proposed("bosun", "", "The logs are in /var/log..."),
		proposed("lookout", "acme/widgets", "the map lives in docs"),
		proposed("lookout", "", "the map lives in docs"),
		proposed("lookout", "acme/gadgets", "the map lives in docs"),
		proposed("purser", "", "the build needs make"),
		proposed("cooper", "", "a line with no stamp is not a note"),
		proposed("gunner", "", "nothing like it is saved"),
	)

	wantChecks(t, it, map[string]map[string]any{
		"bosun||the BUILD needs make":                covered("2026-09-01 (run-old): The build needs make"),
		"bosun||tests need  tmux":                    covered("2026-09-02 (run-old): Tests   need tmux."),
		"bosun||The logs are in /var/log...":         covered("2026-09-03 (run-old): the logs are in /var/log"),
		"lookout|acme/widgets|the map lives in docs": covered("2026-09-04 (run-old): The map lives in docs!"),
		"lookout||the map lives in docs":             unlabeled,
		"lookout|acme/gadgets|the map lives in docs": unlabeled,
		"purser||the build needs make":               unlabeled,
		"cooper||a line with no stamp is not a note": unlabeled,
		"gunner||nothing like it is saved":           unlabeled,
	})
}

func TestAProposalAPerRunItemIsStillWaitingOnIsLabeledDuplicate(t *testing.T) {
	r := newCrewRig(t)
	const legacy = "crew-notes-aaaaaaaaaaaaaaaa"
	r.seed(crewNotesItem(legacy, "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "The build needs make.", nil),
		crewNote("n2", "lookout", "repo", "acme/widgets", "the map lives in docs", nil),
	}))
	path := filepath.Join(r.home, "inbox", inbox.AdmiralSession, legacy+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	it, _ := writeRun(t, r, "Brine", "brine",
		proposed("bosun", "", "the build  needs MAKE"),
		proposed("lookout", "acme/widgets", "The map lives in docs"),
		proposed("lookout", "", "the map lives in docs"),
		proposed("lookout", "acme/gadgets", "the map lives in docs"),
		proposed("purser", "", "the build needs make"),
	)

	wantChecks(t, it, map[string]map[string]any{
		"bosun||the build  needs MAKE":               duplicate(legacy, "The build needs make."),
		"lookout|acme/widgets|The map lives in docs": duplicate(legacy, "the map lives in docs"),
		"lookout||the map lives in docs":             unlabeled,
		"lookout|acme/gadgets|the map lives in docs": unlabeled,
		"purser||the build needs make":               unlabeled,
	})
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Errorf("the per-run item changed: %s %v", after, err)
	}
}

func TestOnlyAWaitingCrewNotesItemMakesAProposalADuplicate(t *testing.T) {
	r := newCrewRig(t)
	const answered, removed, waiting = "crew-notes-aaaaaaaaaaaaaaaa", "crew-notes-bbbbbbbbbbbbbbbb", "crew-notes-cccccccccccccccc"
	r.seed(crewNotesItem(answered, "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the answered fact", nil)}))
	r.seed(crewNotesItem(removed, "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the removed fact", nil)}))
	r.seed(crewNotesItem(waiting, "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the waiting fact", nil)}))
	r.seed(crewMemberItem("crew-member-dddddddddddddddd", "scout", adHocDefinition,
		[]map[string]any{crewNote("n1", "lookout", "fleet", "", "the ad hoc fact", nil)}))
	if code, body := r.answerNotes(answered, map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "drop"}}}); code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	if code, body := r.postJSON("/api/inbox/_admiral/"+removed+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "the answered fact"),
		proposed("bosun", "", "the removed fact"),
		proposed("bosun", "", "the waiting fact"),
		proposed("lookout", "", "the ad hoc fact"),
	)

	wantChecks(t, it, map[string]map[string]any{
		"bosun||the answered fact": unlabeled,
		"bosun||the removed fact":  unlabeled,
		"bosun||the waiting fact":  duplicate(waiting, "the waiting fact"),
		"lookout||the ad hoc fact": unlabeled,
	})
}

func TestAnotherFleetsWaitingProposalsAreNeverCompared(t *testing.T) {
	r := newCrewRig(t)
	const theirs, ours = "crew-notes-eeeeeeeeeeeeeeee", "crew-notes-ffffffffffffffff"
	r.seed(crewNotesItem(theirs, "play", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "the other fleet's fact", nil)}))
	r.seed(crewNotesItem(ours, "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "our fleet's fact", nil)}))

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "the other fleet's fact"),
		proposed("bosun", "", "our fleet's fact"),
	)

	wantChecks(t, it, map[string]map[string]any{
		"bosun||the other fleet's fact": unlabeled,
		"bosun||our fleet's fact":       duplicate(ours, "our fleet's fact"),
	})
}

func TestAProposalBothSavedAndWaitingIsLabeledCovered(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", []string{"- 2026-09-01 (run-old): the build needs make"})
	r.seed(crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine",
		[]map[string]any{crewNote("n1", "bosun", "fleet", "", "the build needs make", nil)}))

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw", proposed("bosun", "", "The build needs make."))

	wantChecks(t, it, map[string]map[string]any{"bosun||The build needs make.": covered("2026-09-01 (run-old): the build needs make")})
}

func TestAnAdHocMembersNotesAreNotLabeled(t *testing.T) {
	r := newCrewRig(t)
	putAdHoc(t, r.home, "scout", adHocDefinition)
	r.fillScope("scout", "", []string{"- 2026-09-01 (run-old): the map lives in docs"})
	r.fillScope("bosun", "", []string{"- 2026-09-01 (run-old): the build needs make"})

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "the build needs make"),
		noteOf("scout", "scout", "fleet", "", "the map lives in docs", nil, true),
	)

	wantChecks(t, it, map[string]map[string]any{"bosun||the build needs make": covered("2026-09-01 (run-old): the build needs make")})
	members := crewItems(t, r.home)["crew_member"]
	if len(members) != 1 {
		t.Fatalf("crew_member items = %v, want one", members)
	}
	for _, n := range notesIn(t, members[0], "crew_member") {
		if n["check"] != nil || n["check_ref"] != nil {
			t.Errorf("ad hoc note = %v, want no label", n)
		}
	}
}

// overCap is the item's flagged scopes as "member|scope|repo", sorted.
func overCap(it map[string]any) []string {
	obj, _ := it["crew_notes"].(map[string]any)
	list, _ := obj["over_cap"].([]any)
	out := []string{}
	for _, e := range list {
		s, _ := e.(map[string]any)
		repo, _ := s["repo"].(string)
		out = append(out, fmt.Sprintf("%s|%s|%s", s["member"], s["scope"], repo))
	}
	slices.Sort(out)
	return out
}

func TestAScopeWhoseSavedAndProposedNotesWouldPassThirtyIsFlagged(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", fullScope(30))
	r.fillScope("bosun", "acme/widgets", fullScope(28))
	r.fillScope("lookout", "", append([]string{"# a heading is not a note", ""}, fullScope(29)...))
	r.fillScope("purser", "acme/widgets", fullScope(28))
	r.seed(crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine",
		[]map[string]any{crewNote("n1", "lookout", "fleet", "", "a fact another item waits on", nil)}))

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "one more than thirty"),
		proposed("bosun", "acme/widgets", "the twenty-ninth"),
		proposed("bosun", "acme/widgets", "the thirtieth"),
		proposed("lookout", "", "exactly thirty"),
		proposed("purser", "acme/widgets", "the twenty-ninth"),
		proposed("purser", "acme/widgets", "the thirtieth"),
		proposed("purser", "acme/widgets", "the thirty-first"),
	)

	want := []string{"bosun|fleet|", "purser|repo|acme/widgets"}
	if got := overCap(it); !reflect.DeepEqual(got, want) {
		t.Errorf("over_cap = %v, want %v", got, want)
	}
}

func TestOnlyProposalsThatWouldAddALineCountTowardTheCap(t *testing.T) {
	r := newCrewRig(t)
	for _, member := range []string{"bosun", "cooper", "lookout", "purser"} {
		r.fillScope(member, "", fullScope(30))
	}
	r.fillScope("gunner", "", fullScope(29))
	r.seed(crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine",
		[]map[string]any{crewNote("n1", "purser", "fleet", "", "a fact that still waits", nil)}))

	it, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		noteOf("bosun", "implementer", "fleet", "", "a newer old fact", "2026-10-01 (run-0): old fact 0", false),
		proposed("cooper", "", "old fact 2"),
		proposed("lookout", "", "Old fact 1."),
		proposed("purser", "", "a fact that still waits"),
		proposed("gunner", "", "use make"),
		proposed("gunner", "", "use make"),
	)

	if got, want := overCap(it), []string{"lookout|fleet|", "purser|fleet|"}; !reflect.DeepEqual(got, want) {
		t.Errorf("over_cap = %v, want %v: a replacement and an exact saved fact add no line, a differently written or waiting one does", got, want)
	}
}

func TestEveryMergeChecksTheWholeItemAgain(t *testing.T) {
	r := newCrewRig(t)
	saved := r.fillScope("cooper", "", []string{"- 2026-09-01 (run-old): the logs are in /var/log"})
	r.fillScope("bosun", "", fullScope(29))

	first, _ := writeRun(t, r, "Saltpaw", "saltpaw",
		proposed("bosun", "", "the thirtieth"),
		proposed("lookout", "", "the map lives in docs"),
		proposed("cooper", "", "The logs are in /var/log"),
	)
	if got := overCap(first); len(got) != 0 {
		t.Errorf("over_cap after one run = %v, want none", got)
	}

	r.fillScope("lookout", "", []string{"- 2026-09-02 (run-old): The map lives in docs."})
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	second, _ := writeRun(t, r, "Brine", "brine", proposed("bosun", "", "the thirty-first"))

	wantChecks(t, second, map[string]map[string]any{
		"bosun||the thirtieth":             unlabeled,
		"bosun||the thirty-first":          unlabeled,
		"lookout||the map lives in docs":   covered("2026-09-02 (run-old): The map lives in docs."),
		"cooper||The logs are in /var/log": unlabeled,
	})
	if got, want := overCap(second), []string{"bosun|fleet|"}; !reflect.DeepEqual(got, want) {
		t.Errorf("over_cap = %v, want %v", got, want)
	}
}
