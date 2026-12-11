package inbox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

func crewNote(id, member, scope, repo, text string, replaces any) map[string]any {
	var r any
	if repo != "" {
		r = repo
	}
	return map[string]any{"id": id, "member": member, "role": "implementer", "scope": scope, "repo": r, "note": text, "replaces": replaces}
}

func crewNotesItem(id, fleet, ship string, notes []map[string]any) map[string]any {
	return map[string]any{"version": 1, "id": id, "kind": "crew_notes", "created": "2026-11-10T10:00:00Z",
		"title":      "Crew notes from " + ship,
		"crew_notes": map[string]any{"fleet": fleet, "ship": ship, "run_date": "2026-11-10", "notes": notes}}
}

func crewMemberItem(id, member, definition string, notes []map[string]any) map[string]any {
	if notes == nil {
		notes = []map[string]any{}
	}
	return map[string]any{"version": 1, "id": id, "kind": "crew_member", "created": "2026-11-10T10:00:00Z",
		"title": "Keep ad hoc member " + member + "?",
		"crew_member": map[string]any{"fleet": "work", "ship": "Saltpaw", "run_date": "2026-11-10", "member": member, "role": member,
			"definition": definition, "notes": notes}}
}

type crewRig struct {
	t    *testing.T
	s    *inbox.Service
	home string
	srv  *httptest.Server
	recs func() []map[string]any
	runs int // ended through writeRun
}

func newCrewRig(t *testing.T) *crewRig {
	t.Helper()
	s, home, srv := newInbox(t)
	s.Fleet = workFleet
	return &crewRig{t: t, s: s, home: home, srv: srv, recs: logOutcomes(t, s)}
}

func (r *crewRig) seed(item map[string]any) {
	r.t.Helper()
	writeItem(r.t, shipDir(r.t, r.home, inbox.AdmiralSession), item["id"].(string)+".json", item)
	r.s.Refresh()
}

func (r *crewRig) answerNotes(id string, body any) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes", body)
}

func (r *crewRig) answerMember(id, decision string) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/inbox/_admiral/"+id+"/crew-member", map[string]any{"decision": decision})
}

func (r *crewRig) postJSON(path string, body any) (int, map[string]any) {
	r.t.Helper()
	b, _ := json.Marshal(body)
	code, text := post(r.t, r.srv.URL+path, string(b))
	var out map[string]any
	_ = json.Unmarshal([]byte(text), &out)
	return code, out
}

func (r *crewRig) notesFile(member, repo string) string {
	if repo == "" {
		return filepath.Join(crewDirOf(r.home), "memory", member, "fleet.md")
	}
	return filepath.Join(crewDirOf(r.home), "memory", member, "repos", filepath.FromSlash(repo)+".md")
}

func (r *crewRig) fileLines(path string) []string {
	r.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatalf("%v", err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func (r *crewRig) assertNoCrewWritten() {
	r.t.Helper()
	if _, err := os.Stat(filepath.Join(crewDirOf(r.home), "memory")); !os.IsNotExist(err) {
		r.t.Errorf("crew/memory was written: %v", err)
	}
}

func (r *crewRig) assertUnanswered(id string) {
	r.t.Helper()
	if _, err := os.Stat(filepath.Join(r.home, "inbox", inbox.AdmiralSession, id+".answer.json")); !os.IsNotExist(err) {
		r.t.Errorf("%s has an answer: %v", id, err)
	}
}

func fullScope(n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("- 2026-10-%02d (run-%d): old fact %d", i%28+1, i, i))
	}
	return out
}

func (r *crewRig) fillScope(member, repo string, lines []string) string {
	r.t.Helper()
	p := r.notesFile(member, repo)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func threeNotes() []map[string]any {
	return []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "the build needs make", nil),
		crewNote("n2", "bosun", "repo", "acme/widgets", "tests need tmux", nil),
		crewNote("n3", "lookout", "fleet", "", "the lookout fact", nil),
	}
}

func TestTheNotesAnswerWritesKeptAndEditedNotesAndNothingForADrop(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{
		"n1": map[string]any{"decision": "keep"},
		"n2": map[string]any{"decision": "edit", "note": "tests need tmux and a Mac"},
		"n3": map[string]any{"decision": "drop"},
	}})
	if code != 200 || body["answered"] != "crew-notes-0123456789abcdef" {
		t.Fatalf("answer = %d %v", code, body)
	}
	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 1 || got[0] != "- 2026-11-10 (Saltpaw): the build needs make" {
		t.Errorf("bosun fleet notes = %q", got)
	}
	if got := r.fileLines(r.notesFile("bosun", "acme/widgets")); len(got) != 1 || got[0] != "- 2026-11-10 (Saltpaw): tests need tmux and a Mac" {
		t.Errorf("bosun repo notes = %q", got)
	}
	if _, err := os.Stat(r.notesFile("lookout", "")); !os.IsNotExist(err) {
		t.Errorf("a dropped note was written: %v", err)
	}

	a := answerOf(t, r.home, "crew-notes-0123456789abcdef")
	ns, _ := a["notes"].(map[string]any)
	if a["kind"] != "crew_notes" || a["version"] != float64(1) || a["answered"] == nil || len(ns) != 3 ||
		ns["n1"].(map[string]any)["decision"] != "keep" || ns["n3"].(map[string]any)["decision"] != "drop" {
		t.Errorf("answer file = %v", a)
	}
	if e := ns["n2"].(map[string]any); e["decision"] != "edit" || e["note"] != "tests need tmux and a Mac" {
		t.Errorf("answer file n2 = %v", e)
	}

	recs := r.recs()
	got := map[string]map[string]any{}
	for _, rec := range recs {
		if rec["item"] == "crew-notes-0123456789abcdef" {
			got[rec["note"].(string)] = rec
		}
	}
	for note, want := range map[string]string{"n1": "crew_note_kept", "n2": "crew_note_edited", "n3": "crew_note_dropped"} {
		rec := got[note]
		if rec == nil || rec["event"] != want {
			t.Errorf("record for %s = %v, want %s", note, rec, want)
			continue
		}
		if rec["kind"] != "crew_notes" || rec["member"] == nil || rec["scope"] == nil {
			t.Errorf("record for %s = %v, want kind, member and scope", note, rec)
		}
	}
}

func TestAnEditMovesTheScopeAndClearsReplacesWithNull(t *testing.T) {
	r := newCrewRig(t)
	old := "2026-10-01 (old): the build needs nothing"
	r.fillScope("bosun", "", []string{"- " + old})
	r.seed(crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "the build needs make", old),
		crewNote("n2", "bosun", "fleet", "", "the repo uses go", nil),
	}))
	code, body := r.answerNotes("crew-notes-aaaaaaaaaaaaaaaa", map[string]any{"notes": map[string]any{
		"n1": map[string]any{"decision": "edit", "replaces": nil},
		"n2": map[string]any{"decision": "edit", "scope": "repo", "repo": "acme/gadgets"},
	}})
	if code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	want := []string{"- " + old, "- 2026-11-10 (Saltpaw): the build needs make"}
	if got := r.fileLines(r.notesFile("bosun", "")); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("fleet notes = %q, want the old line kept and the note appended, as replaces is null", got)
	}
	if got := r.fileLines(r.notesFile("bosun", "acme/gadgets")); len(got) != 1 || got[0] != "- 2026-11-10 (Saltpaw): the repo uses go" {
		t.Errorf("gadgets notes = %q, want the note moved to the repo scope", got)
	}
}

func TestTheNotesAnswerNeedsADecisionForEveryNoteAndNoOther(t *testing.T) {
	for name, notes := range map[string]map[string]any{
		"a missing decision":                     {"n1": map[string]any{"decision": "keep"}, "n2": map[string]any{"decision": "keep"}},
		"an unknown id":                          {"n1": map[string]any{"decision": "keep"}, "n2": map[string]any{"decision": "keep"}, "n3": map[string]any{"decision": "keep"}, "n9": map[string]any{"decision": "keep"}},
		"a bad decision":                         {"n1": map[string]any{"decision": "maybe"}, "n2": map[string]any{"decision": "keep"}, "n3": map[string]any{"decision": "keep"}},
		"an edit with a note that has a newline": {"n1": map[string]any{"decision": "edit", "note": "a\nb"}, "n2": map[string]any{"decision": "keep"}, "n3": map[string]any{"decision": "keep"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
			if code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": notes}); code != 400 {
				t.Errorf("answer = %d %v, want 400", code, body)
			}
			r.assertNoCrewWritten()
			r.assertUnanswered("crew-notes-0123456789abcdef")
		})
	}
}

func TestANoteThatDoesNotFitRefusesTheWholeAnswerWith409NamingIt(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "acme/widgets", fullScope(30))
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{
		"n1": map[string]any{"decision": "keep"},
		"n2": map[string]any{"decision": "keep"}, // the full scope, with no replaces
		"n3": map[string]any{"decision": "keep"},
	}})
	if code != 409 || body["note"] != "n2" || body["error"] == nil {
		t.Fatalf("answer = %d %v, want 409 with note n2", code, body)
	}
	if _, err := os.Stat(r.notesFile("bosun", "")); !os.IsNotExist(err) {
		t.Errorf("n1 was written although n2 did not fit: %v", err)
	}
	if _, err := os.Stat(r.notesFile("lookout", "")); !os.IsNotExist(err) {
		t.Errorf("n3 was written although n2 did not fit: %v", err)
	}
	if got := r.fileLines(r.notesFile("bosun", "acme/widgets")); len(got) != 30 {
		t.Errorf("the full scope holds %d lines, want 30", len(got))
	}
	r.assertUnanswered("crew-notes-0123456789abcdef")
}

func TestAReplacesThatMatchesALineReplacesItInPlaceEvenInAFullScope(t *testing.T) {
	r := newCrewRig(t)
	lines := fullScope(30)
	r.fillScope("bosun", "acme/widgets", lines)
	replaced := strings.TrimPrefix(lines[7], "- ")
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "repo", "acme/widgets", "tests need tmux", replaced),
	}))
	if code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}}); code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	want := append([]string{}, lines...)
	want[7] = "- 2026-11-10 (Saltpaw): tests need tmux"
	if got := r.fileLines(r.notesFile("bosun", "acme/widgets")); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes = %q, want line 8 replaced where it stood", got)
	}
}

func TestAReplacesThatMatchesNothingIs409AndWritesNothing(t *testing.T) {
	r := newCrewRig(t)
	path := r.fillScope("bosun", "", fullScope(2))
	before, _ := os.ReadFile(path)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "the build needs make", "2026-10-01 (old): a line that is not there"),
	}))
	code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}})
	if code != 409 || body["note"] != "n1" {
		t.Fatalf("answer = %d %v, want 409 with note n1", code, body)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the scope changed")
	}
	r.assertUnanswered("crew-notes-0123456789abcdef")
}

func TestTheSameFactAlreadyInTheScopeIsNotWrittenAgain(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", []string{"- 2026-09-01 (Earlier): the build needs make"})
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "the build needs make", nil),
	}))
	if code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}}); code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 1 {
		t.Errorf("notes = %q, want the one line it had", got)
	}
}

func TestACrewNotesItemIsAnsweredOnce(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()[:1]))
	body := map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}}
	if code, b := r.answerNotes("crew-notes-0123456789abcdef", body); code != 200 {
		t.Fatalf("first answer = %d %v", code, b)
	}
	if code, _ := r.answerNotes("crew-notes-0123456789abcdef", body); code != 409 {
		t.Errorf("second answer = %d, want 409", code)
	}
}

func TestTheGenericAnswerRouteRefusesTheCrewKinds(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	r.seed(crewMemberItem("crew-member-0123456789abcdef", "scout", adHocDefinition, nil))
	for id, route := range map[string]string{"crew-notes-0123456789abcdef": "crew-notes", "crew-member-0123456789abcdef": "crew-member"} {
		code, body := r.postJSON("/api/inbox/_admiral/"+id+"/answer", map[string]any{"answers": map[string]any{}})
		if code != 400 || !strings.Contains(fmt.Sprint(body["error"]), route) {
			t.Errorf("%s: answer = %d %v, want 400 naming %s", id, code, body, route)
		}
		r.assertUnanswered(id)
	}
}

func TestAnItemOfAFleetThatIsNoLongerConfiguredIsRefusedAndWritesNothing(t *testing.T) {
	r := newCrewRig(t)
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "gone", "Saltpaw", threeNotes()[:1]))
	code, body := r.answerNotes("crew-notes-0123456789abcdef", map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}})
	if code < 400 {
		t.Errorf("answer = %d %v, want a refusal", code, body)
	}
	if _, err := os.Stat(filepath.Join(r.home, "fleets")); !os.IsNotExist(err) {
		t.Errorf("fleets/ was written: %v", err)
	}
	r.assertUnanswered("crew-notes-0123456789abcdef")
}

func (r *crewRig) adHocPath() string { return filepath.Join(crewDirOf(r.home), "ad-hoc", "scout.md") }

func (r *crewRig) seedMember(notes []map[string]any) {
	r.t.Helper()
	putAdHoc(r.t, r.home, "scout", adHocDefinition)
	r.seed(crewMemberItem("crew-member-0123456789abcdef", "scout", adHocDefinition, notes))
}

func TestKeepingAnAdHocMemberWritesItToTheFleetWithoutItsAdHocLinesAndMovesItsNotes(t *testing.T) {
	r := newCrewRig(t)
	r.seedMember([]map[string]any{crewNote("n1", "scout", "repo", "acme/widgets", "the map lives in docs", nil)})
	code, body := r.answerMember("crew-member-0123456789abcdef", "keep")
	if code != 200 || body["answered"] != "crew-member-0123456789abcdef" {
		t.Fatalf("answer = %d %v", code, body)
	}
	raw, err := os.ReadFile(filepath.Join(crewDirOf(r.home), "scout.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nname: scout\nrole: scout\nbased-on: implementer\npick-me-when: a run needs a map of the repo\n---\n\nMap the repo.\n"
	if string(raw) != want {
		t.Errorf("scout.md = %q, want %q", raw, want)
	}
	if got := r.fileLines(r.notesFile("scout", "acme/widgets")); len(got) != 1 || got[0] != "- 2026-11-10 (Saltpaw): the map lives in docs" {
		t.Errorf("scout notes = %q", got)
	}
	if _, err := os.Lstat(r.adHocPath()); !os.IsNotExist(err) {
		t.Errorf("the ad hoc file is still there: %v", err)
	}
	a := answerOf(t, r.home, "crew-member-0123456789abcdef")
	if a["kind"] != "crew_member" || a["decision"] != "keep" || a["file_removed"] != true || a["version"] != float64(1) || a["answered"] == nil {
		t.Errorf("answer file = %v", a)
	}
	var rec map[string]any
	for _, x := range r.recs() {
		if x["event"] == "crew_member_kept" {
			rec = x
		}
	}
	if rec["item"] != "crew-member-0123456789abcdef" || rec["kind"] != "crew_member" || rec["member"] != "scout" {
		t.Errorf("crew_member_kept = %v", rec)
	}
}

func TestKeepingAnAdHocMemberIsRefusedWith409AndWritesNothingWhenItCannotBeKeptAsSeen(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(r *crewRig)
		notes []map[string]any
	}{
		"a fleet member of that name exists": {func(r *crewRig) {
			if err := os.WriteFile(filepath.Join(crewDirOf(r.home), "scout.md"), []byte("---\nname: scout\nrole: scout\nbased-on: implementer\npick-me-when: x\n---\n\nHand made.\n"), 0o600); err != nil {
				r.t.Fatal(err)
			}
		}, nil},
		"the ad hoc file changed": {func(r *crewRig) {
			if err := os.WriteFile(r.adHocPath(), []byte(adHocDefinition+"One more line.\n"), 0o600); err != nil {
				r.t.Fatal(err)
			}
		}, nil},
		"the ad hoc file is gone": {func(r *crewRig) {
			if err := os.Remove(r.adHocPath()); err != nil {
				r.t.Fatal(err)
			}
		}, nil},
		"a note does not fit its scope": {func(r *crewRig) {
			r.fillScope("scout", "", fullScope(30))
		}, []map[string]any{crewNote("n1", "scout", "fleet", "", "the map lives in docs", nil)}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMember(c.notes)
			c.setup(r)
			code, body := r.answerMember("crew-member-0123456789abcdef", "keep")
			if code != 409 {
				t.Fatalf("answer = %d %v, want 409", code, body)
			}
			r.assertUnanswered("crew-member-0123456789abcdef")
			if name == "a fleet member of that name exists" {
				if b, _ := os.ReadFile(filepath.Join(crewDirOf(r.home), "scout.md")); !strings.Contains(string(b), "Hand made.") {
					t.Error("the fleet member was overwritten")
				}
			} else if _, err := os.Stat(filepath.Join(crewDirOf(r.home), "scout.md")); !os.IsNotExist(err) {
				t.Errorf("scout.md was written: %v", err)
			}
			if name == "the ad hoc file is gone" {
				return
			}
			if _, err := os.Lstat(r.adHocPath()); err != nil {
				t.Errorf("the ad hoc file is gone: %v", err)
			}
		})
	}
}

func TestDroppingAnAdHocMemberRemovesTheUnchangedFileAndWritesNoNotes(t *testing.T) {
	r := newCrewRig(t)
	r.seedMember([]map[string]any{crewNote("n1", "scout", "fleet", "", "the map lives in docs", nil)})
	code, body := r.answerMember("crew-member-0123456789abcdef", "drop")
	if code != 200 || body["file_removed"] != true {
		t.Fatalf("answer = %d %v, want 200 and file_removed", code, body)
	}
	if _, err := os.Lstat(r.adHocPath()); !os.IsNotExist(err) {
		t.Errorf("the ad hoc file is still there: %v", err)
	}
	r.assertNoCrewWritten()
	if _, err := os.Stat(filepath.Join(crewDirOf(r.home), "scout.md")); !os.IsNotExist(err) {
		t.Errorf("scout.md was written: %v", err)
	}
	if a := answerOf(t, r.home, "crew-member-0123456789abcdef"); a["decision"] != "drop" || a["file_removed"] != true {
		t.Errorf("answer file = %v", a)
	}
	var found bool
	for _, x := range r.recs() {
		found = found || x["event"] == "crew_member_dropped"
	}
	if !found {
		t.Error("no crew_member_dropped record")
	}
}

func TestDroppingAnAdHocMemberLeavesAChangedFile(t *testing.T) {
	r := newCrewRig(t)
	r.seedMember(nil)
	changed := adHocDefinition + "The engineer edited this.\n"
	if err := os.WriteFile(r.adHocPath(), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := r.answerMember("crew-member-0123456789abcdef", "drop")
	if code != 200 || body["file_removed"] != false {
		t.Fatalf("answer = %d %v, want 200 and file_removed false", code, body)
	}
	if b, _ := os.ReadFile(r.adHocPath()); string(b) != changed {
		t.Error("the changed file was touched")
	}
}

func TestRemovingACrewItemFromTheInboxCountsAsDroppingIt(t *testing.T) {
	r := newCrewRig(t)
	r.seedMember([]map[string]any{crewNote("n1", "scout", "fleet", "", "the map lives in docs", nil)})
	r.seed(crewNotesItem("crew-notes-0123456789abcdef", "work", "Saltpaw", threeNotes()))
	for _, id := range []string{"crew-member-0123456789abcdef", "crew-notes-0123456789abcdef"} {
		if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
			t.Fatalf("remove %s = %d %v", id, code, body)
		}
	}
	if _, err := os.Lstat(r.adHocPath()); !os.IsNotExist(err) {
		t.Errorf("removing the member item left the ad hoc file: %v", err)
	}
	r.assertNoCrewWritten()
	seen := map[string]int{}
	for _, x := range r.recs() {
		seen[fmt.Sprint(x["event"])]++
	}
	if seen["crew_note_dropped"] != 3 || seen["crew_member_dropped"] != 1 || seen["item_removed"] != 0 {
		t.Errorf("records = %v, want 3 crew_note_dropped, 1 crew_member_dropped and no item_removed", seen)
	}
}

func TestAMemberItemOfAFleetThatIsNoLongerConfiguredRefusesKeepAndDropWithAConflict(t *testing.T) {
	for _, decision := range []string{"keep", "drop"} {
		t.Run(decision, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMember([]map[string]any{crewNote("n1", "scout", "fleet", "", "the map lives in docs", nil)})
			r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }
			code, body := r.answerMember("crew-member-0123456789abcdef", decision)
			if code != 409 {
				t.Errorf("answer = %d %v, want 409", code, body)
			}
			if _, err := os.Stat(r.adHocPath()); err != nil {
				t.Errorf("the ad hoc file was touched: %v", err)
			}
			if _, err := os.Stat(filepath.Join(crewDirOf(r.home), "scout.md")); !os.IsNotExist(err) {
				t.Errorf("a fleet member was written: %v", err)
			}
			r.assertUnanswered("crew-member-0123456789abcdef")
		})
	}
}

func TestKeepingAnAdHocItemNamedLikeABuiltInIsRefusedAndWritesNothing(t *testing.T) {
	r := newCrewRig(t)
	r.s.BuiltIns = func(string) []string { return []string{"scout"} }
	r.seedMember([]map[string]any{crewNote("n1", "scout", "fleet", "", "the map lives in docs", nil)})
	code, body := r.answerMember("crew-member-0123456789abcdef", "keep")
	if code != 409 {
		t.Fatalf("answer = %d %v, want 409", code, body)
	}
	r.assertUnanswered("crew-member-0123456789abcdef")
	r.assertNoCrewWritten()
	if _, err := os.Stat(filepath.Join(crewDirOf(r.home), "scout.md")); !os.IsNotExist(err) {
		t.Errorf("scout.md was written: %v", err)
	}
	if _, err := os.Lstat(r.adHocPath()); err != nil {
		t.Errorf("the ad hoc file is gone: %v", err)
	}
}

func TestRemovingAMemberItemSaysWhetherTheFileWentAndTheRecordsNameTheShip(t *testing.T) {
	r := newCrewRig(t)
	r.seedMember(nil)
	code, body := r.postJSON("/api/inbox/_admiral/crew-member-0123456789abcdef/remove", map[string]any{})
	if code != 200 || body["file_removed"] != true || body["forgotten"] != true {
		t.Fatalf("remove = %d %v, want file_removed true", code, body)
	}
	for _, x := range r.recs() {
		if x["event"] == "crew_member_dropped" && x["ship"] != "Saltpaw" {
			t.Errorf("record ship = %v, want Saltpaw", x["ship"])
		}
	}
	r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }
	r.seed(crewMemberItem("crew-member-fedcba9876543210", "scout", adHocDefinition, nil))
	if code, body := r.postJSON("/api/inbox/_admiral/crew-member-fedcba9876543210/remove", map[string]any{}); code != 200 || body["file_removed"] != false {
		t.Errorf("remove with no fleet = %d %v, want file_removed false", code, body)
	}
}

func source(run, ship, date string) map[string]any {
	return map[string]any{"run": run, "ship": ship, "run_date": date}
}

// fleetNote is a proposal of a fleet's crew notes item.
func fleetNote(id, text, status string, sources ...map[string]any) map[string]any {
	n := crewNote(id, "bosun", "fleet", "", text, nil)
	n["status"], n["sources"] = status, sources
	return n
}

// seedFleetItem seeds the open item of fleet work, opened by the ship Opener on 2026-11-10.
func (r *crewRig) seedFleetItem(notes ...map[string]any) string {
	r.t.Helper()
	const opened = "2026-11-10T10:00:00.000000001Z"
	id := "crew-notes-" + idHash("work", opened)
	item := crewNotesItem(id, "work", "Opener", notes)
	item["crew_notes"].(map[string]any)["opened"] = opened
	r.seed(item)
	return id
}

func keep() map[string]any { return map[string]any{"decision": "keep"} }

// keepAll answers every proposal of the item with keep.
func (r *crewRig) keepAll(item map[string]any) {
	r.t.Helper()
	decisions := map[string]any{}
	for _, n := range notesIn(r.t, item, "crew_notes") {
		decisions[n["id"].(string)] = keep()
	}
	if code, body := r.answerNotes(item["id"].(string), map[string]any{"notes": decisions}); code != 200 {
		r.t.Fatalf("answer = %d %v", code, body)
	}
}

func (r *crewRig) itemBytes(id string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.home, "inbox", inbox.AdmiralSession, id+".json"))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestAnsweringClosesTheFleetsItemAndALaterRunOpensANewOne(t *testing.T) {
	r := newCrewRig(t)
	writeRun(t, r, "Saltpaw", "saltpaw", proposed("bosun", "", "the build needs make"))
	item, id := writeRun(t, r, "Brine", "brine", proposed("bosun", "", "tests need tmux"))
	r.keepAll(item)
	if open := openItems(t, r.home, "work"); len(open) != 0 {
		t.Fatalf("open items after the answer = %v, want none", open)
	}
	answered := r.itemBytes(id)

	next, nextID := writeRun(t, r, "Gale", "gale", proposed("bosun", "", "the logs are in /var/log"))

	if nextID == id || next["crew_notes"].(map[string]any)["ship"] != "Gale" {
		t.Errorf("next item = %s %v, want a new id opened by Gale, not %s", nextID, next["crew_notes"], id)
	}
	if got := texts(notesIn(t, next, "crew_notes")); len(got) != 1 || got[0] != "the logs are in /var/log" {
		t.Errorf("next item's notes = %q, want only the later run's", got)
	}
	if r.itemBytes(id) != answered {
		t.Error("the answered item was rewritten")
	}
}

// wantCarried checks the fleet's next item holds exactly these rows, by text, each checked and with its sources.
func (r *crewRig) wantCarried(old string, want map[string][]string) map[string]any {
	r.t.Helper()
	r.s.CheckCrewQueue(context.Background())
	next, id := openItem(r.t, r.home)
	if id == old {
		r.t.Fatalf("the open item is still %s", old)
	}
	rows := rowsByNote(r.t, next)
	if len(rows) != len(want) {
		r.t.Fatalf("carried rows = %v, want %v", rows, want)
	}
	for text, sources := range want {
		if rows[text] == nil {
			r.t.Fatalf("carried rows = %v, want %q among them", rows, text)
		}
		wantSources(r.t, rows[text], sources...)
		if rows[text]["status"] != "checked" {
			r.t.Errorf("%s: status = %v, want checked", text, rows[text]["status"])
		}
	}
	return next
}

// processingItem is an item with one checked proposal, n1, and two still processing, n2 and n3.
func (r *crewRig) processingItem() string {
	r.t.Helper()
	second := fleetNote("n2", "tests need tmux", "processing", source("run-b", "Gale", "2026-11-09"), source("run-c", "Fathom", "2026-11-07"))
	second["role"], second["replaces"], second["check"] = "reviewer", "2026-10-01 (old): tests need nothing", "extends"
	return r.seedFleetItem(
		fleetNote("n1", "the build needs make", "checked", source("run-a", "Saltpaw", "2026-11-08")),
		second,
		fleetNote("n3", "the logs are in /var/log", "processing", source("run-d", "Brine", "2026-11-11")),
	)
}

var carried = map[string][]string{
	"tests need tmux":          {"run-b|Gale|2026-11-09", "run-c|Fathom|2026-11-07"},
	"the logs are in /var/log": {"run-d|Brine|2026-11-11"},
}

func TestProposalsStillProcessingAtTheAnswerMoveToTheNextItem(t *testing.T) {
	r := newCrewRig(t)
	id := r.processingItem()

	code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{"n1": keep()}})
	if code != 200 {
		t.Fatalf("answer = %d %v, want 200 with a decision for the checked proposal only", code, body)
	}

	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 1 || got[0] != "- 2026-11-08 (Saltpaw): the build needs make" {
		t.Errorf("saved notes = %q, want only the checked proposal", got)
	}
	if ns, _ := answerOf(t, r.home, id)["notes"].(map[string]any); len(ns) != 1 || ns["n1"] == nil {
		t.Errorf("answered notes = %v, want n1 only", ns)
	}
	for _, rec := range r.recs() {
		if rec["item"] == id && rec["note"] != "n1" {
			t.Errorf("record for a proposal that was not answered: %v", rec)
		}
	}
	next := r.wantCarried(id, carried)
	obj := next["crew_notes"].(map[string]any)
	if obj["ship"] != "Fathom" || obj["run_date"] != "2026-11-07" {
		t.Errorf("ship and run_date = %v %v, want the first carried proposal's earliest source", obj["ship"], obj["run_date"])
	}
	if n := rowsByNote(t, next)["tests need tmux"]; n["role"] != "reviewer" || n["replaces"] != "2026-10-01 (old): tests need nothing" {
		t.Errorf("carried row = %v, want its role and replaces kept", n)
	}

	later, laterID := writeRun(t, r, "Kite", "kite", proposed("bosun", "", "a later fact"))
	if laterID != next["id"] || len(notesIn(t, later, "crew_notes")) != 3 {
		t.Errorf("a later run's item = %s %v, want it to join %v", laterID, later["crew_notes"], next["id"])
	}
}

// A proposal written before runs shared an item says it is processing by its check alone, and names no run.
func TestAProcessingProposalWithNoSourcesIsCarriedWithItsItemsRun(t *testing.T) {
	for _, c := range answers {
		t.Run(c.name, func(t *testing.T) {
			r := newCrewRig(t)
			n := crewNote("n1", "bosun", "fleet", "", "an old fact", nil)
			n["check"] = "processing"
			id := "crew-notes-aaaaaaaaaaaaaaaa"
			r.seed(crewNotesItem(id, "work", "Opener", []map[string]any{n}))

			if code, body := c.answer(r, id); code != 200 {
				t.Fatalf("close = %d %v", code, body)
			}

			next := r.wantCarried(id, map[string][]string{"an old fact": {"aaaaaaaaaaaaaaaa|Opener|2026-11-10"}})
			if obj := next["crew_notes"].(map[string]any); obj["ship"] != "Opener" || obj["run_date"] != "2026-11-10" {
				t.Errorf("ship and run_date = %v %v, want the closed item's", obj["ship"], obj["run_date"])
			}
		})
	}
}

func TestADecisionOnAProcessingProposalIs400AndChangesNothing(t *testing.T) {
	r := newCrewRig(t)
	id := r.seedFleetItem(
		fleetNote("n1", "the build needs make", "checked", source("run-a", "Saltpaw", "2026-11-08")),
		fleetNote("n2", "tests need tmux", "processing", source("run-b", "Gale", "2026-11-09")),
		fleetNote("n3", "the logs are in /var/log", "processing", source("run-d", "Brine", "2026-11-11")),
	)
	before := r.itemBytes(id)

	code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{"n1": keep(), "n2": keep(), "n3": keep()}})

	if code != 400 {
		t.Errorf("answer = %d %v, want 400", code, body)
	}
	r.assertNoCrewWritten()
	r.assertUnanswered(id)
	if open := openItems(t, r.home, "work"); len(open) != 1 || r.itemBytes(id) != before {
		t.Errorf("open items = %v, want the seeded one untouched", open)
	}
}

func TestAnItemStillAllProcessingClosesWithNoDecisionsAndCarriesEverything(t *testing.T) {
	r := newCrewRig(t)
	id := r.seedFleetItem(fleetNote("n1", "tests need tmux", "processing", source("run-b", "Gale", "2026-11-09")))

	if code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{}}); code != 200 {
		t.Fatalf("answer = %d %v, want 200", code, body)
	}
	r.assertNoCrewWritten()
	r.wantCarried(id, map[string][]string{"tests need tmux": {"run-b|Gale|2026-11-09"}})
}

func TestRemovingAFleetsItemDropsTheCheckedProposalsAndCarriesTheRest(t *testing.T) {
	r := newCrewRig(t)
	id := r.processingItem()

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	r.assertNoCrewWritten()
	r.wantCarried(id, carried)
	if ns, _ := answerOf(t, r.home, id)["notes"].(map[string]any); len(ns) != 1 || ns["n1"] == nil {
		t.Errorf("answered notes = %v, want n1 dropped and nothing else", ns)
	}
	var dropped []any
	for _, rec := range r.recs() {
		if rec["event"] == "crew_note_dropped" {
			dropped = append(dropped, rec["note"])
		}
	}
	if len(dropped) != 1 || dropped[0] != "n1" {
		t.Errorf("dropped records = %v, want n1 only", dropped)
	}
}

func TestARefusedAnswerCarriesNothing(t *testing.T) {
	r := newCrewRig(t)
	r.fillScope("bosun", "", fullScope(30))
	id := r.processingItem()
	before := r.itemBytes(id)

	code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{"n1": keep()}})

	if code != 409 || body["note"] != "n1" {
		t.Errorf("answer = %d %v, want 409 naming n1", code, body)
	}
	r.assertUnanswered(id)
	if open := openItems(t, r.home, "work"); len(open) != 1 || r.itemBytes(id) != before {
		t.Errorf("open items = %v, want the seeded one untouched", open)
	}
}

func TestASavedLineNamesTheEarliestSourceRun(t *testing.T) {
	r := newCrewRig(t)
	id := r.seedFleetItem(
		fleetNote("n1", "the build needs make", "checked",
			source("run-a", "Later", "2026-11-12"), source("run-b", "Earliest", "2026-11-07"), source("run-c", "Middle", "2026-11-09")),
		fleetNote("n2", "tests need tmux", "checked",
			source("run-a", "Later", "2026-11-12"), source("run-d", "First", "2026-11-08"), source("run-e", "Second", "2026-11-08")),
		fleetNote("n3", "the logs are in /var/log", "checked",
			source("run-a", "Later", "2026-11-12"), source("run-b", "Earliest", "2026-11-07")),
	)

	code, body := r.answerNotes(id, map[string]any{"notes": map[string]any{
		"n1": keep(), "n2": keep(),
		"n3": map[string]any{"decision": "edit", "note": "the logs are in /tmp"},
	}})
	if code != 200 {
		t.Fatalf("answer = %d %v", code, body)
	}
	want := []string{
		"- 2026-11-07 (Earliest): the build needs make",
		"- 2026-11-08 (First): tests need tmux",
		"- 2026-11-07 (Earliest): the logs are in /tmp",
	}
	if got := r.fileLines(r.notesFile("bosun", "")); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("saved notes = %q, want %q", got, want)
	}
}

const makeRoomID = "crew-notes-0123456789abcdef"

func savedRemoval(member, repo, line string) map[string]any {
	e := map[string]any{"member": member, "scope": "fleet", "line": strings.TrimPrefix(line, "- "), "decision": "remove"}
	if repo != "" {
		e["scope"], e["repo"] = "repo", repo
	}
	return e
}

func savedReplacement(member, repo, line, note string) map[string]any {
	e := savedRemoval(member, repo, line)
	e["decision"], e["note"] = "replace", note
	return e
}

func (r *crewRig) setNow() {
	// 23:30 five hours west of UTC is already the next day in UTC.
	at := time.Date(2027, 3, 4, 23, 30, 0, 0, time.FixedZone("west", -5*3600))
	r.s.Now = func() time.Time { return at }
}

func (r *crewRig) crewNoteRecords() []map[string]any {
	var out []map[string]any
	for _, rec := range r.recs() {
		if strings.HasPrefix(fmt.Sprint(rec["event"]), "crew_note_") {
			out = append(out, rec)
		}
	}
	return out
}

// wantUntouched checks a refused answer left the scope file as it was seeded and wrote no answer.
func (r *crewRig) wantUntouched(path string, lines []string) {
	r.t.Helper()
	if got := r.fileLines(path); strings.Join(got, "\n") != strings.Join(lines, "\n") {
		r.t.Errorf("%s = %q, want it unchanged", path, got)
	}
	r.assertUnanswered(makeRoomID)
}

func TestASavedLineRemovalMakesRoomForAKeptNoteInTheSameAnswer(t *testing.T) {
	r := newCrewRig(t)
	lines := fullScope(30)
	path := r.fillScope("bosun", "acme/widgets", lines)
	r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "repo", "acme/widgets", "tests need tmux", nil),
	}))

	code, body := r.answerNotes(makeRoomID, map[string]any{
		"notes": map[string]any{"n1": keep()},
		"saved": []any{savedRemoval("bosun", "acme/widgets", lines[7])},
	})

	if code != 200 {
		t.Fatalf("answer = %d %v, want 200", code, body)
	}
	want := append(append(append([]string{}, lines[:7]...), lines[8:]...), "- 2026-11-10 (Saltpaw): tests need tmux")
	if got := r.fileLines(path); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes = %q, want line 8 gone and the kept note last", got)
	}
}

func TestAnAnswerThatStillDoesNotFitSaysWhichScopeIsOverAndByHowMany(t *testing.T) {
	repoScope := func(over float64) []any {
		return []any{map[string]any{"member": "bosun", "scope": "repo", "repo": "acme/widgets", "over": over}}
	}
	lines := fullScope(30)
	two := []map[string]any{
		crewNote("n1", "bosun", "repo", "acme/widgets", "tests need tmux", nil),
		crewNote("n2", "bosun", "repo", "acme/widgets", "the build needs make", nil),
	}
	for name, c := range map[string]struct {
		saved []any
		note  string
		over  []any
	}{
		"no saved changes":                  {nil, "n1", repoScope(2)},
		"one removal leaves one too many":   {[]any{savedRemoval("bosun", "acme/widgets", lines[0])}, "n2", repoScope(1)},
		"a replacement keeps its line slot": {[]any{savedReplacement("bosun", "acme/widgets", lines[0], "a newer fact")}, "n1", repoScope(2)},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			path := r.fillScope("bosun", "acme/widgets", lines)
			r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", two))

			code, body := r.answerNotes(makeRoomID, map[string]any{
				"notes": map[string]any{"n1": keep(), "n2": keep()}, "saved": c.saved,
			})

			if code != 409 || body["note"] != c.note || body["error"] == nil {
				t.Errorf("answer = %d %v, want 409 naming note %s", code, body, c.note)
			}
			if !reflect.DeepEqual(body["over_cap"], any(c.over)) {
				t.Errorf("over_cap = %v, want %v", body["over_cap"], c.over)
			}
			r.wantUntouched(path, lines)
		})
	}
}

func TestAKeptReplacementFreesItsLineForAKeptNoteListedBeforeIt(t *testing.T) {
	r := newCrewRig(t)
	lines := fullScope(30)
	path := r.fillScope("bosun", "", lines)
	r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "tests need tmux", nil),
		crewNote("n2", "bosun", "fleet", "", "old fact 6", strings.TrimPrefix(lines[3], "- ")),
	}))

	code, body := r.answerNotes(makeRoomID, map[string]any{"notes": map[string]any{"n1": keep(), "n2": keep()}})

	if code != 200 {
		t.Fatalf("answer = %d %v, want 200", code, body)
	}
	want := append(append(append([]string{}, lines[:3]...), lines[4:]...), "- 2026-11-10 (Saltpaw): tests need tmux")
	if got := r.fileLines(path); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes = %q, want line 4 gone and the new note last", got)
	}
}

func TestAFullFleetScopeIsNamedInTheRefusalWithoutARepo(t *testing.T) {
	r := newCrewRig(t)
	lines := fullScope(30)
	path := r.fillScope("bosun", "", lines)
	r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", threeNotes()[:1]))

	code, body := r.answerNotes(makeRoomID, map[string]any{"notes": map[string]any{"n1": keep()}})

	want := []any{map[string]any{"member": "bosun", "scope": "fleet", "over": float64(1)}}
	if code != 409 || !reflect.DeepEqual(body["over_cap"], any(want)) {
		t.Errorf("answer = %d %v, want 409 with over_cap %v", code, body, want)
	}
	r.wantUntouched(path, lines)
}

func TestASavedLineReplacementIsDatedTheAnswersUTCDateAndNamesTheEngineer(t *testing.T) {
	r := newCrewRig(t)
	r.setNow()
	lines := fullScope(3)
	path := r.fillScope("bosun", "", lines)
	r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", threeNotes()[2:])) // a lookout proposal, so bosun's scope changes only by saved
	code, body := r.answerNotes(makeRoomID, map[string]any{
		"notes": map[string]any{"n3": map[string]any{"decision": "drop"}},
		"saved": []any{savedReplacement("bosun", "", lines[1], "the build needs make 4")},
	})

	if code != 200 {
		t.Fatalf("answer = %d %v, want 200", code, body)
	}
	want := []string{lines[0], "- 2027-03-05 (engineer): the build needs make 4", lines[2]}
	if got := r.fileLines(path); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestASavedLineThatIsGoneRefusesTheAnswerAndNamesTheEntry(t *testing.T) {
	lines := fullScope(3)
	gone := "- 2026-10-01 (old): a line that is not there"
	for name, bad := range map[string]map[string]any{
		"a removal":            savedRemoval("bosun", "", gone),
		"a replacement":        savedReplacement("bosun", "", gone, "a newer fact"),
		"an unknown member":    savedRemoval("ghost", "", lines[0]),
		"the wrong repo scope": savedRemoval("bosun", "acme/gadgets", lines[0]),
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			path := r.fillScope("bosun", "", lines)
			r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", threeNotes()[:1]))

			code, body := r.answerNotes(makeRoomID, map[string]any{
				"notes": map[string]any{"n1": keep()},
				"saved": []any{savedRemoval("bosun", "", lines[2]), bad},
			})

			if _, named := body["note"]; code != 409 || body["saved"] != float64(1) || named || body["error"] == nil {
				t.Errorf("answer = %d %v, want 409 naming saved entry 1 and no note", code, body)
			}
			r.wantUntouched(path, lines)
			if recs := r.crewNoteRecords(); len(recs) != 0 {
				t.Errorf("records of a refused answer = %v", recs)
			}
		})
	}
}

func TestAMalformedSavedEntryIs400AndWritesNothing(t *testing.T) {
	lines := fullScope(3)
	removal := func(change func(e map[string]any)) []any {
		e := savedRemoval("bosun", "", lines[0])
		change(e)
		return []any{e}
	}
	replacement := func(note string) []any { return []any{savedReplacement("bosun", "", lines[0], note)} }
	for name, saved := range map[string][]any{
		"an unknown decision":            removal(func(e map[string]any) { e["decision"] = "keep" }),
		"an unknown scope":               removal(func(e map[string]any) { e["scope"] = "global" }),
		"a repo entry with no repo":      removal(func(e map[string]any) { e["scope"] = "repo" }),
		"a fleet entry with a repo":      removal(func(e map[string]any) { e["repo"] = "acme/widgets" }),
		"a removal with a note":          removal(func(e map[string]any) { e["note"] = "a newer fact" }),
		"a replacement with no note":     removal(func(e map[string]any) { e["decision"] = "replace" }),
		"a note over 300 characters":     replacement(strings.Repeat("x", 301)),
		"a note with a newline":          replacement("a\nb"),
		"two entries naming one line":    {savedRemoval("bosun", "", lines[0]), savedReplacement("bosun", "", lines[0], "a newer fact")},
		"the line a kept note replaces":  {savedRemoval("bosun", "", lines[1])},
		"a valid entry before a bad one": {savedRemoval("bosun", "", lines[0]), map[string]any{"member": "bosun", "scope": "fleet", "line": "x", "decision": "keep"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			path := r.fillScope("bosun", "", lines)
			r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", []map[string]any{
				crewNote("n1", "bosun", "fleet", "", "the build needs make", strings.TrimPrefix(lines[1], "- ")),
			}))

			code, body := r.answerNotes(makeRoomID, map[string]any{"notes": map[string]any{"n1": keep()}, "saved": saved})

			if code != 400 {
				t.Errorf("answer = %d %v, want 400", code, body)
				return
			}
			r.wantUntouched(path, lines)
		})
	}
}

func TestTheAnswerFileAndOutcomesRecordTheSavedLineChanges(t *testing.T) {
	r := newCrewRig(t)
	lines := fullScope(2)
	// The same line text in two scopes is two different saved lines.
	r.fillScope("bosun", "", lines)
	r.fillScope("bosun", "acme/widgets", lines)
	r.seed(crewNotesItem(makeRoomID, "work", "Saltpaw", threeNotes()[2:]))
	saved := []any{savedRemoval("bosun", "", lines[0]), savedReplacement("bosun", "acme/widgets", lines[0], "a newer fact")}

	code, body := r.answerNotes(makeRoomID, map[string]any{
		"notes": map[string]any{"n3": map[string]any{"decision": "drop"}}, "saved": saved,
	})

	if code != 200 {
		t.Fatalf("answer = %d %v, want 200", code, body)
	}
	if got := answerOf(t, r.home, makeRoomID)["saved"]; !reflect.DeepEqual(got, any(saved)) {
		t.Errorf("answer file saved = %v, want it as sent, %v", got, saved)
	}
	got := map[string]string{}
	for _, rec := range r.crewNoteRecords() {
		if rec["event"] == "crew_note_dropped" {
			continue
		}
		if rec["item"] != makeRoomID || rec["kind"] != "crew_notes" || rec["member"] != "bosun" || rec["ship"] != "Saltpaw" {
			t.Errorf("record = %v, want item, kind, member and ship", rec)
		}
		got[fmt.Sprint(rec["event"])] = fmt.Sprint(rec["scope"])
	}
	want := map[string]string{"crew_note_removed": "fleet", "crew_note_replaced": "repo"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved change records (event: scope) = %v, want %v", got, want)
	}
}
