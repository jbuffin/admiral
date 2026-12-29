package inbox_test

// The merge plan is the one way to answer crew notes, and a scope too large for one plan is planned in parts.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

// unanswered is every open crew notes item, as the page reads them.
func (r *planRig) unanswered() []planItem {
	r.t.Helper()
	r.s.Refresh()
	var out []planItem
	for _, it := range getInbox(r.t, r.srv.URL) {
		if _, err := os.Stat(answerFile(r.home, it.ID)); err != nil {
			out = append(out, it)
		}
	}
	return out
}

// nearlyFullScope is nearlyFull with the weight spread over one scope's proposals, so fewer of them take less room.
func (r *planRig) nearlyFullScope(short int, texts []string) string {
	r.t.Helper()
	const opened = "2026-11-10T10:00:00.000000001Z"
	id := "crew-notes-" + idHash("work", opened)
	build := func(padding int) ([]byte, map[string]any) {
		var notes []map[string]any
		for i, text := range texts {
			// The weight is all in the later half, so the part that stays has room to take some of it back.
			weight := 0
			if i >= len(texts)/2 {
				weight = padding
			}
			notes = append(notes, heavyNote(fmt.Sprintf("n%d", i+1), "bosun", text, bulkSource(fmt.Sprintf("r%d", i), weight)))
		}
		item := crewNotesItem(id, "work", "Opener", notes)
		o := item["crew_notes"].(map[string]any)
		o["opened"], o["scopes"] = opened, []any{scopeRow("bosun")}
		b, err := json.Marshal(item)
		if err != nil {
			r.t.Fatal(err)
		}
		return b, item
	}
	bare, _ := build(0)
	b, item := build((readCap - short - len(bare)) / (len(texts) - len(texts)/2))
	r.seed(item)
	if err := os.WriteFile(itemFile(r.home, id), b, 0o600); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func TestAScopeTooLargeForOnePlanIsPlannedAndAcceptedInParts(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	var texts []string
	for i := range 20 {
		texts = append(texts, fmt.Sprintf("cask %02d %s", i, strings.Repeat("x", 140)))
	}
	id := r.nearlyFullScope(3<<10, texts)

	r.check()
	r.quiet()

	r.wantState("bosun", "", "ready")
	first, waiting := r.open().texts(), r.overflowNotes()
	if len(first) == 0 || len(first) >= len(texts) {
		t.Fatalf("first part = %d of %d notes, want some and not all", len(first), len(texts))
	}
	if len(waiting) != len(texts)-len(first) || r.moreWaiting() != len(waiting) {
		t.Fatalf("part %d, overflow %d, more_waiting %d, want the rest waiting", len(first), len(waiting), r.moreWaiting())
	}
	if size := len(r.itemBytes(id)); size > readCap {
		t.Fatalf("item is %d bytes", size)
	}

	for range 2 * len(texts) {
		open := r.unanswered()
		if len(open) == 0 {
			break
		}
		plans := map[string]any{}
		for _, s := range open[0].CrewNotes.Scopes {
			if s.State == "ready" {
				plans[s.ID] = s.Plan
			}
		}
		if len(plans) > 0 {
			if code, body := r.accept(open[0].ID, plans, nil); code != 200 {
				t.Fatalf("accept = %d %v", code, body)
			}
		}
		r.quiet()
	}

	if open, left := r.unanswered(), r.overflowNotes(); len(open) != 0 || len(left) != 0 {
		t.Fatalf("still open %d, still waiting %d", len(open), len(left))
	}
	saved := r.fileLines(r.notesFile("bosun", ""))
	for _, text := range texts {
		n := len(slices.DeleteFunc(slices.Clone(saved), func(l string) bool { return !strings.HasSuffix(l, text) }))
		if n != 1 {
			t.Errorf("%q is saved %d times, want once", text[:7], n)
		}
	}
}

func TestAPlanThatCannotEvenBeMarkedFailedIsNotMadeAgainUntilSomethingChanges(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	id := r.nearlyFull(40)
	calls := func(when string, want int) {
		t.Helper()
		if got := r.judge.made(); len(got) != want {
			t.Errorf("model calls %s = %v, want %d", when, got, want)
		}
	}

	r.check()
	calls("at first", 1)
	r.quiet()
	r.quiet()
	calls("while nothing changes", 0)
	if got := r.all(); got["n1"] != "the deck is oak" {
		t.Fatalf("proposals = %v, want n1 kept", got)
	}

	r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): the hull is tarred"})
	r.quiet()
	r.quiet()
	calls("after the saved notes change", 1)

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/retry", map[string]any{}); code != 200 {
		t.Fatalf("retry = %d %v", code, body)
	}
	r.check()
	r.quiet()
	calls("after a retry", 1)
}

func (r *planRig) sourceCount(id, note string) int {
	r.t.Helper()
	var item struct {
		CrewNotes struct {
			Notes []struct {
				ID      string
				Sources []any
			}
		} `json:"crew_notes"`
	}
	if err := json.Unmarshal([]byte(r.itemBytes(id)), &item); err != nil {
		r.t.Fatal(err)
	}
	for _, n := range item.CrewNotes.Notes {
		if n.ID == note {
			return len(n.Sources)
		}
	}
	r.t.Fatalf("no note %s in %s", note, id)
	return 0
}

// stderrDuring is what the service printed while act ran.
func stderrDuring(t *testing.T, act func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	was := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = was }()
	act()
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSourcesLeftOffNearTheReadCapAreLogged(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	// Room for a few more runs before the room kept for the states and warnings.
	id := r.nearlyFull(16<<10 + 300)

	before := r.sourceCount(id, "n1")

	out := stderrDuring(t, func() {
		for range 8 {
			r.propose(proposed("bosun", "", "the deck is oak"))
		}
	})

	if got := r.sourceCount(id, "n1"); got <= before || got >= before+8 {
		t.Fatalf("sources went %d to %d over 8 repeats, want some added and some left off", before, got)
	}
	logged := slices.ContainsFunc(strings.Split(out, "\n"), func(l string) bool {
		return strings.HasPrefix(l, "admiral: ") && strings.Contains(l, id) && strings.Contains(l, "source")
	})
	if !logged {
		t.Errorf("no line says that sources were left off %s:\n%s", id, out)
	}
}

func TestTheRetiredCrewAnswersAreUnknownRoutes(t *testing.T) {
	r := newPlanRig(t)
	const consolidation = "consolidation-0123456789abcdef"
	writeItem(t, shipDir(t, r.home, inbox.AdmiralSession), consolidation+".json", map[string]any{
		"version": 1, "id": consolidation, "kind": "consolidation", "created": "2026-11-10T10:00:00Z", "title": "Consolidate crew notes",
		"consolidation": map[string]any{"fleet": "work", "changes": []any{}},
	})
	notes := r.seedFleetItem(fleetNote("n1", "the deck is oak", "processing", source("a", "Saltpaw", "2026-11-10")))
	was := homeFiles(t, r.home)
	unknownCode, unknown := post(t, r.srv.URL+"/api/inbox/_admiral/"+notes+"/no-such-answer", "{}")

	for path, body := range map[string]string{
		notes + "/crew-notes":            `{"notes":{"n1":{"decision":"keep"}}}`,
		notes + "/crew-notes/n1/dismiss": `{}`,
		consolidation + "/consolidation": `{"decision":"accept"}`,
	} {
		code, got := post(t, r.srv.URL+"/api/inbox/_admiral/"+path, body)
		if code != unknownCode || got != unknown {
			t.Errorf("POST %s = %d %q, want %d %q", path, code, got, unknownCode, unknown)
		}
	}

	if got := homeFiles(t, r.home); !reflect.DeepEqual(got, was) {
		t.Errorf("a retired route changed files: %d before, %d now", len(was), len(got))
	}
	r.assertNoCrewWritten()
}

// servedCrewNotes is the one crew notes item of the list, with every field it carries.
func (r *planRig) servedCrewNotes() map[string]any {
	r.t.Helper()
	r.s.Refresh()
	res, err := http.Get(r.srv.URL + "/api/inbox")
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	var list struct{ Items []map[string]any }
	if err := json.Unmarshal(b, &list); err != nil {
		r.t.Fatal(err)
	}
	for _, it := range list.Items {
		if it["kind"] == "crew_notes" {
			return it
		}
	}
	r.t.Fatalf("no crew notes item in %s", b)
	return nil
}

func TestAPlannedNoteCarriesNoCheckLabels(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	r.wantState("bosun", "", "ready")

	notes := r.servedCrewNotes()["crew_notes"].(map[string]any)["notes"].([]any)
	for _, field := range []string{"check", "check_ref", "check_item", "status"} {
		if v, ok := notes[0].(map[string]any)[field]; ok {
			t.Errorf("note has %s = %v", field, v)
		}
	}
}

// The installed iOS app reads these.
func TestTheCrewNotesItemKeepsTheFieldsTheAppReads(t *testing.T) {
	r := newPlanRig(t)
	r.propose(proposed("bosun", "", "tests need tmux"))

	it := r.servedCrewNotes()
	object := it["crew_notes"].(map[string]any)
	for _, field := range []string{"id", "title"} {
		if s, _ := it[field].(string); s == "" {
			t.Errorf("item %s = %v", field, it[field])
		}
	}
	date, _ := object["run_date"].(string)
	if object["fleet"] != "work" || object["ship"] != "Saltpaw" || date == "" || len(object["notes"].([]any)) != 1 {
		t.Errorf("crew_notes = %v", object)
	}
}

func TestAnsweredItemsOfTheOldShapesAreLeftAsTheyAre(t *testing.T) {
	r := newPlanRig(t)
	dir := shipDir(t, r.home, inbox.AdmiralSession)
	const notes, consolidation = "crew-notes-aaaaaaaaaaaaaaaa", "consolidation-0123456789abcdef"
	writeItem(t, dir, notes+".json", crewNotesItem(notes, "work", "Brine",
		[]map[string]any{crewNote("n1", "bosun", "fleet", "", "tests need tmux", nil)}))
	writeItem(t, dir, consolidation+".json", map[string]any{
		"version": 1, "id": consolidation, "kind": "consolidation", "created": "2026-11-10T10:00:00Z", "title": "Consolidate crew notes",
		"consolidation": map[string]any{"fleet": "work", "changes": []any{}},
	})
	for _, id := range []string{notes, consolidation} {
		writeItem(t, dir, id+".answer.json", map[string]any{"version": 1, "item": id})
	}
	was := homeFiles(t, r.home)

	r.migrate()
	r.check()
	r.s.Refresh()

	if got := homeFiles(t, r.home); !reflect.DeepEqual(got, was) {
		t.Errorf("answered items changed: %d files before, %d now", len(was), len(got))
	}
	getInbox(t, r.srv.URL)
}

func TestRemoveClearsAProposalWhoseFailureDidNotFitTheItem(t *testing.T) {
	r := newPlanRig(t)
	id := r.nearlyFull(20)
	r.check()
	r.check()
	if s := r.wantState("bosun", "", "failed"); !strings.Contains(s.Error, "Remove this item") {
		t.Fatalf("error = %q", s.Error)
	}
	if strings.Contains(string(r.itemBytes(id)), "Remove this item") {
		t.Fatal("the failure fit the item, so this test covers nothing")
	}

	r.judge.made()

	resp, err := http.Post(r.srv.URL+"/api/inbox/_admiral/"+id+"/remove", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove = %d %s", resp.StatusCode, body)
	}
	r.check()

	if left := r.unanswered(); len(left) != 0 {
		t.Errorf("open items = %d, want none", len(left))
	}
	if got := r.judge.made(); len(got) != 0 {
		t.Errorf("model calls after Remove = %v, want none", got)
	}
}
