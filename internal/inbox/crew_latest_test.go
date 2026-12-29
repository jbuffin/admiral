// Tests of the fleet's latest accepted crew note change, which outlives the item's page.
package inbox_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
)

type latestChange struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Changes int    `json:"changes"`
	LeftOut int    `json:"left_out"`
	// Proposals is how many Undo puts back.
	Proposals int `json:"proposals"`
}

func latestOf(t *testing.T, url string) *latestChange {
	t.Helper()
	res, err := http.Get(url + "/api/fleets/work/crew/notes/change")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Change *latestChange `json:"change"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != 200 {
		t.Fatalf("GET change = %d %v", res.StatusCode, err)
	}
	return out.Change
}

func wantLatest(t *testing.T, got *latestChange, id string, changes int) {
	t.Helper()
	if got == nil || got.ID != id || got.Changes != changes || got.At == "" {
		t.Errorf("latest change = %+v, want item %s with %d changes", got, id, changes)
	}
}

func changesIn(scopes []accScope) (n int) {
	for _, s := range scopes {
		for _, c := range s.Changes {
			if c.Action != "skip" {
				n++
			}
		}
	}
	return n
}

func TestTheLatestAcceptedChangeIsServedAcrossARestartUntilItIsUndone(t *testing.T) {
	r, it := twoScopesPlanned(t)
	if got := latestOf(t, r.srv.URL); got != nil {
		t.Fatalf("latest change before any accept = %+v, want none", got)
	}

	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)

	mux := http.NewServeMux()
	(&inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet}).Routes(mux)
	restarted := httptest.NewServer(mux)
	defer restarted.Close()
	wantLatest(t, latestOf(t, restarted.URL), it.ID, changesIn(it.CrewNotes.Scopes))
	if got, want := latestOf(t, restarted.URL).Proposals, len(it.CrewNotes.Notes); want == 0 || got != want {
		t.Errorf("proposals Undo puts back = %d, want %d", got, want)
	}

	r.mustUndo(it.ID)

	if got := latestOf(t, r.srv.URL); got != nil {
		t.Errorf("latest change after undo = %+v, want none", got)
	}
}

func TestALaterAcceptReplacesTheLatestChangeAndARefusedUndoKeepsIt(t *testing.T) {
	r, it := twoScopesPlanned(t)
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
	r.judge.reply = addAll
	r.propose(proposed("bosun", "", "the gate runs on Ubuntu"))
	r.quiet()
	next := r.view()

	r.mustAccept(next.ID, plansOf(next.CrewNotes.Scopes...), nil)

	wantLatest(t, latestOf(t, r.srv.URL), next.ID, 1)

	writeFile(t, r.notesFile("bosun", ""), oldNinja+"\n")
	if code, body := r.undo(next.ID); code != 409 {
		t.Fatalf("undo = %d %v, want 409", code, body)
	}
	wantLatest(t, latestOf(t, r.srv.URL), next.ID, 1)
}

// leavingOut leaves out every change that writes or removes a line.
func leavingOut(scopes []accScope) map[string]any {
	left := map[string]any{}
	for _, s := range scopes {
		for _, c := range s.Changes {
			if c.Action != "skip" {
				left[c.ID] = map[string]any{"leave_out": true}
			}
		}
	}
	return left
}

func TestAnAcceptThatOnlyDroppedProposalsIsTheLatestChangeAndUndoes(t *testing.T) {
	r, it := twoScopesPlanned(t)
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), leavingOut(it.CrewNotes.Scopes))

	got := latestOf(t, r.srv.URL)
	if got == nil || got.ID != it.ID || got.Changes != 0 || got.LeftOut != 3 || got.At == "" {
		t.Fatalf("latest change = %+v, want item %s with 3 notes left out", got, it.ID)
	}
	// Nothing was written, so a later edit of a saved note is no reason to refuse.
	writeFile(t, r.notesFile("bosun", ""), oldNinja+"\n")

	r.mustUndo(it.ID)

	if got := latestOf(t, r.srv.URL); got != nil {
		t.Errorf("latest change after undo = %+v, want none", got)
	}
	r.wantRawNotes("bosun", "", oldNinja+"\n")
	if again := r.view(); len(again.CrewNotes.Notes) != 3 {
		t.Errorf("waiting after undo = %+v, want the 3 proposals", again.CrewNotes.Notes)
	}
}

func TestAnAcceptThatChangedAndDroppedNothingIsNotTheLatestChange(t *testing.T) {
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""), handKept)
	r.judge.reply = combineSaved
	if code, id := r.tidy(); code != 200 || id == "" {
		t.Fatalf("tidy = %d %q", code, id)
	}
	r.quiet()
	it := r.view()

	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), leavingOut(it.CrewNotes.Scopes))

	if got := latestOf(t, r.srv.URL); got != nil {
		t.Errorf("latest change = %+v, want none", got)
	}
}

func TestAnUnreadableChangeRecordIsSkippedForTheLatestChange(t *testing.T) {
	r, it := twoScopesPlanned(t)
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
	records, err := filepath.Glob(filepath.Join(r.home, "crew-changes", "*", it.ID+".json"))
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %v %v", records, err)
	}
	writeFile(t, filepath.Join(filepath.Dir(records[0]), "broken.json"), "{")

	wantLatest(t, latestOf(t, r.srv.URL), it.ID, changesIn(it.CrewNotes.Scopes))
}

func TestTheLatestChangeOfAnUnknownFleetIs404(t *testing.T) {
	r := newPlanRig(t)
	res, err := http.Get(r.srv.URL + "/api/fleets/nowhere/crew/notes/change")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Errorf("GET = %d, want 404", res.StatusCode)
	}
}

func TestALineThatStayedBecauseOfAChoiceIsNotCountedAsAChange(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.replying([]any{kept("", "p1"), kept("", "p2")}, []any{coveredBy("p1", "s1")})
	r.propose(proposed("bosun", "", newBuild), proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	covering := slices.IndexFunc(s.Changes, func(c accChange) bool { return c.Note == newBuild })
	if covering < 0 {
		t.Fatalf("changes = %+v", s.Changes)
	}

	r.mustAccept(it.ID, plansOf(s), map[string]any{s.Changes[covering].ID: map[string]any{"leave_out": true}})

	wantLatest(t, latestOf(t, r.srv.URL), it.ID, 1)
}

// tidyState is where the change read says the fleet's tidy stands, as "state item", or "null".
func (r *planRig) tidyState() string {
	r.t.Helper()
	res, err := http.Get(r.srv.URL + "/api/fleets/work/crew/notes/change")
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]json.RawMessage
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != 200 {
		r.t.Fatalf("GET change = %d %v", res.StatusCode, err)
	}
	var tidy *struct{ State, Item string }
	if err := json.Unmarshal(out["tidy"], &tidy); err != nil {
		r.t.Fatalf("tidy = %q: %v", out["tidy"], err)
	}
	if tidy == nil {
		return "null"
	}
	return tidy.State + " " + tidy.Item
}

func (r *planRig) wantTidyState(want string) {
	r.t.Helper()
	if got := r.tidyState(); got != want {
		r.t.Errorf("tidy = %q, want %q", got, want)
	}
}

func TestTheChangeReadSaysWhereATidyStandsUntilNothingOfItIsWaiting(t *testing.T) {
	r := newPlanRig(t)
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", fullScope(2))
	r.wantTidyState("null")

	_, id := r.tidy()
	r.wantTidyState("checking " + id)
	r.check()
	r.wantTidyState("ready " + id)
	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	r.wantTidyState("null")
}

func TestATidyThatFindsNothingIsNoLongerWaiting(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(2))
	r.tidy()

	r.check()

	r.wantTidyState("null")
}

func TestAFailedTidyAndOneWithNoRoomYetAreStillSaid(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(2))
	_, id := r.tidy()
	path := filepath.Join(shipDir(t, r.home, inbox.AdmiralSession), id+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(b, []byte(`"state":"working"`), []byte(`"state":"failed"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	r.wantTidyState("failed " + id)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(r.home, "crew-overflow", "work.json")
	writeFile(t, state, `{"last_id":1,"tidies":[{"member":"bosun","scope":"fleet"}]}`)
	r.wantTidyState("waiting ")
}
