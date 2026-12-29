// Tests of what accepting a merge plan does when the engineer's choices, or the size of the notes, change its result.
package inbox_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/judge"
)

// replying makes the model answer with these kept and left-out entries.
func (r *planRig) replying(keep, leaveOut []any) {
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{"keep": keep, "leave_out": leaveOut}}, nil
	}
}

func kept(note string, from ...any) map[string]any {
	return map[string]any{"from": from, "note": note, "replaces": false, "reason": "new"}
}

func coveredBy(by string, from ...any) map[string]any {
	return map[string]any{"from": from, "covered_by": by, "reason": "said already"}
}

func (r *planRig) keptBy(body map[string]any) string {
	r.t.Helper()
	b, err := json.Marshal(body["kept"])
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

const (
	newBuild   = "make builds it, and also tests it"
	editedNote = "make tests too"
)

func TestASavedNoteCoveredByAChangeTheEngineerDidNotTakeStaysSaved(t *testing.T) {
	for name, c := range map[string]struct {
		choice map[string]any
		added  string
	}{
		"left out": {map[string]any{"leave_out": true}, ""},
		"edited":   {map[string]any{"note": editedNote}, "- 2026-11-10 (Saltpaw): " + editedNote + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			r.replying([]any{kept("", "p1")}, []any{coveredBy("p1", "s1")})
			r.propose(proposed("bosun", "", newBuild))
			r.quiet()
			it := r.view()
			s := it.scope(t, "bosun", "")

			code, body := r.accept(it.ID, plansOf(s), map[string]any{s.change(t, "add").ID: c.choice})

			if code != 200 {
				t.Fatalf("accept = %d %v", code, body)
			}
			r.wantRawNotes("bosun", "", savedFact+"\n"+c.added)
			if got, want := r.keptBy(body), `{"`+s.ID+`":{"saved":1}}`; got != want {
				t.Errorf("kept = %s, want %s", got, want)
			}
		})
	}
}

func TestALineCoveredThroughAnotherStaysWithItWhenTheChangeIsLeftOut(t *testing.T) {
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""), savedFact+"\n"+oldPort+"\n")
	r.replying([]any{kept(newBuild, "s1", "p1")}, []any{coveredBy("s1", "s2")})
	r.propose(proposed("bosun", "", "make tests it"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")

	r.mustAccept(it.ID, plansOf(s), map[string]any{s.change(t, "combine").ID: map[string]any{"leave_out": true}})

	r.wantRawNotes("bosun", "", savedFact+"\n"+oldPort+"\n")
}

func twoSayingOneThing(t *testing.T) (*planRig, accItem, accScope) {
	t.Helper()
	r := newPlanRig(t)
	r.replying([]any{kept("", "p1")}, []any{coveredBy("p1", "p2")})
	r.propose(proposed("bosun", "", newBuild), proposed("bosun", "", "the tests run from make"))
	r.quiet()
	it := r.view()
	return r, it, it.scope(t, "bosun", "")
}

func TestAProposalCoveredByALeftOutChangeIsDroppedWithIt(t *testing.T) {
	r, it, s := twoSayingOneThing(t)

	r.mustAccept(it.ID, plansOf(s), map[string]any{s.change(t, "add").ID: map[string]any{"leave_out": true}})

	recs := r.crewNoteRecords()
	if len(recs) != 2 || recs[0]["event"] != "crew_note_dropped" || recs[1]["event"] != "crew_note_dropped" {
		t.Errorf("records = %v, want both dropped", recs)
	}
	if got := r.openItems(); len(got) != 0 {
		t.Errorf("open items = %v, want none", got)
	}
}

func TestAProposalCoveredByAnEditedChangeWaitsForTheNextPlan(t *testing.T) {
	r, it, s := twoSayingOneThing(t)

	code, body := r.accept(it.ID, plansOf(s), map[string]any{s.change(t, "add").ID: map[string]any{"note": editedNote}})

	if code != 200 {
		t.Fatalf("accept = %d %v", code, body)
	}
	if got, want := r.keptBy(body), `{"`+s.ID+`":{"waiting":1}}`; got != want {
		t.Errorf("kept = %s, want %s", got, want)
	}
	next := r.view()
	if want := []string{"n2 the tests run from make"}; next.ID == it.ID || !slices.Equal(next.noteIDs(), want) {
		t.Errorf("open item %s holds %v, want %v on a new one", next.ID, next.noteIDs(), want)
	}
	if state := next.scope(t, "bosun", "").State; state != "working" {
		t.Errorf("state = %q, want working", state)
	}
}

func TestAScopeWithMoreSavedNotesThanTheCapIsAcceptedAndUndone(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(35))
	before := strings.Join(fullScope(35), "\n") + "\n"
	var from []string
	for i := range 10 {
		from = append(from, fmt.Sprintf("old fact %d", i))
	}
	r.merging("facts zero to nine", false, from...)
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()

	r.mustAccept(it.ID, plansOf(it.scope(t, "bosun", "")), nil)

	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 27 {
		t.Errorf("notes = %d, want 27: %q", len(got), got)
	}
	r.mustUndo(it.ID)
	r.wantRawNotes("bosun", "", before)
}

func TestChoicesThatLeaveMoreThanTheCapAreRefusedEvenWhenTheScopeShrinks(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(37))
	r.replying([]any{
		kept("the first five", "s1", "s2", "s3", "s4", "s5"),
		kept("the next five", "s6", "s7", "s8", "s9", "s10"),
		kept("", "p1"),
	}, []any{})
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	i := slices.IndexFunc(s.Changes, func(c accChange) bool { return c.Note == "the next five" })
	if i < 0 {
		t.Fatalf("changes = %+v", s.Changes)
	}

	code, body := r.accept(it.ID, plansOf(s), map[string]any{s.Changes[i].ID: map[string]any{"leave_out": true}})

	msg, _ := body["error"].(string)
	if code != 400 || !strings.Contains(msg, s.ID) || !strings.Contains(msg, "4 more") {
		t.Errorf("accept = %d %v, want it refused naming %s and 4 more", code, body, s.ID)
	}
	r.wantRawNotes("bosun", "", strings.Join(fullScope(37), "\n")+"\n")
}

func TestOnlyAnEditedNoteIsHeldToTheByteLimit(t *testing.T) {
	long := strings.Repeat("船", 200)
	r := newPlanRig(t)
	r.propose(proposed("bosun", "", long))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	id := s.change(t, "add").ID

	if code, body := r.accept(it.ID, plansOf(s), map[string]any{id: map[string]any{"note": long + "船"}}); code != 400 {
		t.Errorf("accept of a longer edit = %d %v, want it refused", code, body)
	}
	r.mustAccept(it.ID, plansOf(s), map[string]any{id: map[string]any{"note": long}})

	r.wantRawNotes("bosun", "", "- 2026-11-10 (Saltpaw): "+long+"\n")
}

func TestAQueuedTidyUnderAnotherSpellingOfItsRepoIsOneScope(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "acme/widgets", []string{savedFact, oldPort})
	writeFile(t, filepath.Join(r.home, "crew-overflow", "work.json"),
		`{"last_id":0,"tidies":[{"member":"bosun","scope":"repo","repo":"Acme/Widgets"}]}`)

	r.propose(proposed("bosun", "acme/widgets", "tests need tmux"))

	if got := r.view().CrewNotes.Scopes; len(got) != 1 || got[0].Repo != "acme/widgets" {
		t.Errorf("scopes = %+v, want one for acme/widgets", got)
	}
}
