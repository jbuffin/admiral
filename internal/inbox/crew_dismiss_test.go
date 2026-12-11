package inbox_test

import (
	"reflect"
	"testing"
)

func (r *crewRig) dismissNote(id, note string) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/"+note+"/dismiss", nil)
}

func ids(ns []map[string]any) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n["id"].(string))
	}
	return out
}

func TestDismissingANoteTakesItOffTheItemAndWritesNoCrew(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))

	code, body := r.dismissNote("crew-notes-0123456789abcdef", "n2")
	if code != 200 || body["dismissed"] != "n2" || body["answered"] != nil {
		t.Fatalf("dismiss = %d %v, want 200 naming n2 and no answer", code, body)
	}
	it := readItem(t, r.home, "crew-notes-0123456789abcdef")
	if got := ids(notesIn(t, it, "crew_notes")); !reflect.DeepEqual(got, []string{"n1", "n3"}) {
		t.Errorf("notes after the dismissal = %v, want n1 and n3", got)
	}
	if got := ids(dismissedIn(t, it)); !reflect.DeepEqual(got, []string{"n2"}) {
		t.Errorf("dismissed = %v, want n2", got)
	}
	r.assertUnanswered("crew-notes-0123456789abcdef")
	r.assertNoCrewWritten()
	recs := r.recs()
	if len(recs) != 1 || recs[0]["event"] != "crew_note_dropped" || recs[0]["note"] != "n2" || recs[0]["item"] != "crew-notes-0123456789abcdef" {
		t.Errorf("records = %v, want one crew_note_dropped for n2", recs)
	}
}

func TestDismissingTheLastNoteAnswersTheItemWithEveryDismissalAsADrop(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	for _, n := range []string{"n1", "n2"} {
		if code, body := r.dismissNote("crew-notes-0123456789abcdef", n); code != 200 || body["dismissed"] != n {
			t.Fatalf("dismiss %s = %d %v", n, code, body)
		}
	}

	code, body := r.dismissNote("crew-notes-0123456789abcdef", "n3")
	if code != 200 || body["answered"] != "crew-notes-0123456789abcdef" {
		t.Fatalf("last dismiss = %d %v, want the item answered", code, body)
	}
	a := answerOf(t, r.home, "crew-notes-0123456789abcdef")
	ns, _ := a["notes"].(map[string]any)
	if a["kind"] != "crew_notes" || len(ns) != 3 {
		t.Fatalf("answer file = %v, want three notes", a)
	}
	for _, n := range []string{"n1", "n2", "n3"} {
		if d, _ := ns[n].(map[string]any); d["decision"] != "drop" {
			t.Errorf("answer file %s = %v, want drop", n, ns[n])
		}
	}
	r.assertNoCrewWritten()
	if got := len(r.recs()); got != 3 {
		t.Errorf("records = %d, want one per note", got)
	}
	if code, _ := r.dismissNote("crew-notes-0123456789abcdef", "n3"); code != 409 {
		t.Errorf("dismiss on the answered item = %d, want 409", code)
	}
}

func TestTheBulkAnswerAfterADismissalDecidesOnlyTheNotesLeft(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	r.dismissNote("crew-notes-0123456789abcdef", "n3")

	if code, _ := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": keep(), "n2": keep(), "n3": keep()}}); code != 400 {
		t.Errorf("a decision on the dismissed note = %d, want 400", code)
	}
	code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": keep(), "n2": map[string]any{"decision": "drop"}}})
	if code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 1 || got[0] != "- 2026-11-10 (Saltpaw): the build needs make" {
		t.Errorf("bosun fleet notes = %q", got)
	}
	ns, _ := answerOf(t, r.home, "crew-notes-0123456789abcdef")["notes"].(map[string]any)
	if d, _ := ns["n3"].(map[string]any); d["decision"] != "drop" {
		t.Errorf("answer file n3 = %v, want the dismissal as a drop", ns["n3"])
	}
}

func TestRemovingAnItemListsItsDismissedNotesAsDrops(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	r.dismissNote("crew-notes-0123456789abcdef", "n1")

	if code, body := r.postJSON("/api/inbox/_admiral/crew-notes-0123456789abcdef/remove", nil); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	ns, _ := answerOf(t, r.home, "crew-notes-0123456789abcdef")["notes"].(map[string]any)
	if len(ns) != 3 {
		t.Errorf("answer file notes = %v, want all three as drops", ns)
	}
}

func TestADismissedNoteDoesNotComeBackWhenARunProposesItAgain(t *testing.T) {
	r := newCrewRig(t)
	item, id := writeRun(t, r, "Saltpaw", "saltpaw", proposed("bosun", "", "the build needs make"), proposed("bosun", "", "tests need tmux"))
	var gone string
	for _, n := range notesIn(t, item, "crew_notes") {
		if n["note"] == "the build needs make" {
			gone = n["id"].(string)
		}
	}
	if code, body := r.dismissNote(id, gone); code != 200 {
		t.Fatalf("dismiss = %d %v", code, body)
	}

	next, nextID := writeRun(t, r, "Brine", "brine", proposed("bosun", "", "The build needs make."), proposed("bosun", "", "the logs are in /var/log"))
	if nextID != id {
		t.Fatalf("the later run opened %s, want it merged into %s", nextID, id)
	}
	if got := texts(notesIn(t, next, "crew_notes")); !reflect.DeepEqual(got, []string{"tests need tmux", "the logs are in /var/log"}) {
		t.Errorf("notes = %q, want the dismissed fact left out", got)
	}
	d := dismissedIn(t, next)
	if len(d) != 1 || d[0]["id"] != gone || len(sourcesOf(d[0])) != 2 {
		t.Errorf("dismissed = %v, want %s with both runs", d, gone)
	}
	for _, n := range notesIn(t, next, "crew_notes") {
		if n["id"] == gone {
			t.Errorf("a new row reuses the dismissed id %s", gone)
		}
	}
}

func TestDismissingANoteCountsTheFullScopeAgain(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", fullScope(29))
	id := r.seedFleetItem(
		fleetNote("n1", "the build needs make", "checked", source("run-a", "Saltpaw", "2026-11-08")),
		fleetNote("n2", "tests need tmux", "checked", source("run-a", "Saltpaw", "2026-11-08")),
	)
	it := readItem(t, r.home, id)
	it["crew_notes"].(map[string]any)["over_cap"] = []any{map[string]any{"member": "bosun", "scope": "fleet"}}
	r.seed(it)

	if code, body := r.dismissNote(id, "n2"); code != 200 {
		t.Fatalf("dismiss = %d %v", code, body)
	}
	if over := readItem(t, r.home, id)["crew_notes"].(map[string]any)["over_cap"]; over != nil {
		t.Errorf("over_cap = %v, want none once one note fits", over)
	}
}

func TestDismissingAnUnknownNoteIs400AndChangesNothing(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	if code, _ := r.dismissNote("crew-notes-0123456789abcdef", "n9"); code != 400 {
		t.Errorf("dismiss of n9 = %d, want 400", code)
	}
	if got := ids(notesIn(t, readItem(t, r.home, "crew-notes-0123456789abcdef"), "crew_notes")); len(got) != 3 {
		t.Errorf("notes = %v, want all three", got)
	}
	if code, _ := r.dismissNote("crew-notes-ffffffffffffffff", "n1"); code != 404 {
		t.Errorf("dismiss on a missing item = %d, want 404", code)
	}
}

func dismissedIn(t *testing.T, it map[string]any) []map[string]any {
	t.Helper()
	obj, _ := it["crew_notes"].(map[string]any)
	list, _ := obj["dismissed"].([]any)
	var out []map[string]any
	for _, n := range list {
		out = append(out, n.(map[string]any))
	}
	return out
}
