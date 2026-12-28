// Tests of accepting the plans on a crew notes item and undoing that, over the Inbox routes.
package inbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testexe"
)

type accChange struct {
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Note      string   `json:"note"`
	Proposals []string `json:"proposals"`
	Saved     []string `json:"saved"`
	Ships     []string `json:"ships"`
}

type accScope struct {
	ID      string      `json:"id"`
	Member  string      `json:"member"`
	Repo    string      `json:"repo"`
	State   string      `json:"state"`
	Plan    string      `json:"plan"`
	Changes []accChange `json:"changes"`
}

type accItem struct {
	ID        string `json:"id"`
	CrewNotes struct {
		Notes []struct {
			ID     string `json:"id"`
			Note   string `json:"note"`
			Status string `json:"status"`
		} `json:"notes"`
		Scopes []accScope `json:"scopes"`
	} `json:"crew_notes"`
}

// view is the open item with what accepting it needs.
func (r *planRig) view() accItem {
	r.t.Helper()
	id := r.open().ID
	res, err := http.Get(r.srv.URL + "/api/inbox")
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	var list struct{ Items []json.RawMessage }
	if err := json.Unmarshal(b, &list); err != nil {
		r.t.Fatalf("GET /api/inbox: %v in %s", err, b)
	}
	for _, m := range list.Items {
		var head accItem
		if json.Unmarshal(m, &head) == nil && head.ID == id {
			return head
		}
	}
	r.t.Fatalf("item %s is not listed: %s", id, b)
	return accItem{}
}

func (it accItem) scope(t *testing.T, member, repo string) accScope {
	t.Helper()
	for _, s := range it.CrewNotes.Scopes {
		if s.Member == member && s.Repo == repo {
			return s
		}
	}
	t.Fatalf("no scope %s %q in %+v", member, repo, it.CrewNotes.Scopes)
	return accScope{}
}

// noteIDs is each waiting proposal as "id text status".
func (it accItem) noteIDs() []string {
	out := []string{}
	for _, n := range it.CrewNotes.Notes {
		out = append(out, n.ID+" "+n.Note+" "+n.Status)
	}
	slices.Sort(out)
	return out
}

func (s accScope) change(t *testing.T, action string) accChange {
	t.Helper()
	var found []accChange
	for _, c := range s.Changes {
		if c.Action == action {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s %q has %d %s changes, want 1: %+v", s.Member, s.Repo, len(found), action, s.Changes)
	}
	return found[0]
}

func plansOf(scopes ...accScope) map[string]any {
	out := map[string]any{}
	for _, s := range scopes {
		out[s.ID] = s.Plan
	}
	return out
}

func (r *planRig) accept(id string, plans, changes map[string]any) (int, map[string]any) {
	r.t.Helper()
	body := map[string]any{"plans": plans}
	if changes != nil {
		body["changes"] = changes
	}
	return r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/accept", body)
}

func (r *planRig) mustAccept(id string, plans, changes map[string]any) {
	r.t.Helper()
	if code, body := r.accept(id, plans, changes); code != 200 || body["answered"] != id {
		r.t.Fatalf("accept = %d %v, want %s answered", code, body, id)
	}
}

func (r *planRig) undo(id string) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/undo", map[string]any{})
}

func (r *planRig) mustUndo(id string) {
	r.t.Helper()
	if code, body := r.undo(id); code != 200 {
		r.t.Fatalf("undo = %d %v", code, body)
	}
}

// merging makes the model keep the lines holding texts as one note, and add every other proposal.
func (r *planRig) merging(note string, replaces bool, texts ...string) {
	r.judge.reply = func(c planCall) (judge.Reply, error) {
		var from []any
		keep := []any{}
		for _, m := range planLine.FindAllStringSubmatch(c.prompt, -1) {
			named := strings.HasSuffix
			if strings.HasPrefix(m[1], "p") {
				named = strings.HasPrefix
			}
			if slices.ContainsFunc(texts, func(want string) bool { return named(m[2], want) }) {
				from = append(from, m[1])
			} else if strings.HasPrefix(m[1], "p") {
				keep = append(keep, map[string]any{"from": []any{m[1]}, "note": "", "replaces": false, "reason": "new"})
			}
		}
		if len(from) == len(texts) {
			keep = append(keep, map[string]any{"from": from, "note": note, "replaces": replaces, "reason": "same"})
		}
		return judge.Reply{Fields: map[string]any{"keep": keep, "leave_out": []any{}}}, nil
	}
}

func readRaw(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "(no file)"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *planRig) wantRawNotes(member, repo, want string) {
	r.t.Helper()
	if got := readRaw(r.t, r.notesFile(member, repo)); got != want {
		r.t.Errorf("%s %q notes = %q, want %q", member, repo, got, want)
	}
}

const (
	oldPort  = "- 2026-09-02 (run-old): the port is fixed"
	oldNinja = "- 2026-09-03 (run-old): the build uses ninja"
	handKept = "# Notes\n\nkept by hand\n- not a note\n" + savedFact + "\n\n" + oldPort + "\n"
)

// twoScopesPlanned has bosun's fleet scope with a header file and a repo scope with no file, both ready.
func twoScopesPlanned(t *testing.T) (*planRig, accItem) {
	t.Helper()
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""), handKept)
	r.merging("make builds and lints it", false, "make builds it", "make lints too")
	r.propose(proposed("bosun", "", "tests need tmux"), proposed("bosun", "", "make lints too"),
		proposed("bosun", "acme/widgets", "the map lives in docs"))
	r.quiet()
	r.judge.made()
	it := r.view()
	for _, s := range it.CrewNotes.Scopes {
		if s.State != "ready" {
			t.Fatalf("scope %+v, want ready", s)
		}
	}
	return r, it
}

func TestAcceptingWritesEveryNamedScopeAsItsPlanSaysAndKeepsEveryOtherByte(t *testing.T) {
	r, it := twoScopesPlanned(t)

	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)

	lines := r.fileLines(r.notesFile("bosun", ""))
	added := []string{"- 2026-11-10 (Saltpaw): tests need tmux", "- 2026-11-10 (Saltpaw): make builds and lints it"}
	rest := []string{}
	for _, l := range lines {
		if !slices.Contains(added, l) {
			rest = append(rest, l)
		}
	}
	if want := []string{"# Notes", "", "kept by hand", "- not a note", "", oldPort}; !slices.Equal(rest, want) || len(lines) != len(want)+2 {
		t.Errorf("lines = %q, want %q kept in order and %q once each", lines, want, added)
	}
	r.wantRawNotes("bosun", "acme/widgets", "- 2026-11-10 (Saltpaw): the map lives in docs\n")

	answerOf(t, r.home, it.ID)
	if got := r.openItems(); len(got) != 0 {
		t.Errorf("open items = %v, want none", got)
	}
	recs := r.crewNoteRecords()
	if len(recs) != 3 {
		t.Fatalf("outcome records = %v, want one per proposal", recs)
	}
	for _, rec := range recs {
		if rec["member"] != "bosun" || rec["ship"] != "Saltpaw" || rec["item"] != it.ID {
			t.Errorf("record = %v", rec)
		}
	}
}

// openItems is the ids of the unanswered crew notes items.
func (r *planRig) openItems() []string {
	r.t.Helper()
	r.s.Refresh()
	out := []string{}
	for _, it := range getInbox(r.t, r.srv.URL) {
		if _, err := os.Stat(answerFile(r.home, it.ID)); errors.Is(err, os.ErrNotExist) {
			out = append(out, it.ID)
		}
	}
	return out
}

func TestAcceptingAScopeFullOfSavedNotesKeepsItAtTheCap(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(30))
	r.merging("facts zero and one", false, "old fact 0", "old fact 1")
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	s := r.view().scope(t, "bosun", "")

	// Leaving out the merge would make 31.
	id := s.change(t, "combine").ID
	code, body := r.accept(r.view().ID, plansOf(s), map[string]any{id: map[string]any{"leave_out": true}})
	if msg, _ := json.Marshal(body); code != 400 || !strings.Contains(string(msg), s.ID) {
		t.Fatalf("accept past the cap = %d %s, want it refused naming scope %s", code, msg, s.ID)
	}
	over, _ := json.Marshal(body["over_limit"])
	if want := fmt.Sprintf(`{"after":31,"excess":1,"limit":30,"scope":%q}`, s.ID); string(over) != want {
		t.Errorf("over_limit = %s, want %s", over, want)
	}
	r.wantRawNotes("bosun", "", strings.Join(fullScope(30), "\n")+"\n")
	r.assertUnanswered(r.view().ID)

	r.mustAccept(r.view().ID, plansOf(r.view().scope(t, "bosun", "")), nil)
	if got := r.fileLines(r.notesFile("bosun", "")); len(got) != 30 {
		t.Errorf("notes = %d, want 30: %q", len(got), got)
	}
}

func TestAChangeLeftOutKeepsItsSavedLinesAndDropsItsProposals(t *testing.T) {
	r := newPlanRig(t)
	// CRLF endings and no newline at the end, to show nothing is rewritten.
	before := "# Notes\r\n" + savedFact + "\r\n" + oldPort
	writeFile(t, r.notesFile("bosun", ""), before)
	r.merging("make builds and lints it", false, "make builds it", "make lints too")
	r.propose(proposed("bosun", "", "make lints too"), proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	out := map[string]any{"leave_out": true}

	r.mustAccept(it.ID, plansOf(s), map[string]any{s.change(t, "combine").ID: out, s.change(t, "add").ID: out})

	r.wantRawNotes("bosun", "", before)
	if got := r.openItems(); len(got) != 0 {
		t.Errorf("open items = %v, want the proposals dropped", got)
	}
	recs := r.crewNoteRecords()
	if len(recs) != 2 || recs[0]["event"] != "crew_note_dropped" || recs[1]["event"] != "crew_note_dropped" {
		t.Errorf("records = %v, want two dropped", recs)
	}
}

func TestAnEditedChangeWritesTheEngineersText(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")

	r.mustAccept(it.ID, plansOf(s), map[string]any{s.change(t, "add").ID: map[string]any{"note": "tests need tmux and a Mac"}})

	r.wantRawNotes("bosun", "", savedFact+"\n- 2026-11-10 (Saltpaw): tests need tmux and a Mac\n")
	if recs := r.crewNoteRecords(); len(recs) != 1 || recs[0]["event"] != "crew_note_edited" {
		t.Errorf("records = %v, want one edited", recs)
	}
}

func TestAReplaceWritesTheNewLineAndRemovesTheOldOne(t *testing.T) {
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""), savedFact+"\n"+oldPort+"\n")
	r.merging("the build needs ninja", true, "make builds it", "the build needs ninja")
	r.propose(noteOf("bosun", "implementer", "fleet", "", "the build needs ninja", strings.TrimPrefix(savedFact, "- "), false))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	s.change(t, "replace")

	r.mustAccept(it.ID, plansOf(s), nil)

	got := r.fileLines(r.notesFile("bosun", ""))
	slices.Sort(got)
	if want := []string{oldPort, "- 2026-11-10 (Saltpaw): the build needs ninja"}; !slices.Equal(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}
	if recs := r.crewNoteRecords(); len(recs) != 1 || recs[0]["event"] != "crew_note_replaced" {
		t.Errorf("records = %v, want one replaced", recs)
	}
}

func TestAProposalASavedNoteAlreadySaysIsRecordedDroppedAndNotWritten(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "make builds it"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	s.change(t, "skip")

	r.mustAccept(it.ID, plansOf(s), nil)

	r.wantRawNotes("bosun", "", savedFact+"\n")
	if recs := r.crewNoteRecords(); len(recs) != 1 || recs[0]["event"] != "crew_note_dropped" {
		t.Errorf("records = %v, want one dropped", recs)
	}
}

func TestALineHeldTwiceLosesOnlyTheCopiesTheChangeNames(t *testing.T) {
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""), savedFact+"\n"+oldPort+"\n"+savedFact+"\n")
	// The model leaves out the second copy, s3, as said by the first.
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{
			"keep":      []any{map[string]any{"from": []any{"p1"}, "note": "", "replaces": false, "reason": "new"}},
			"leave_out": []any{map[string]any{"from": []any{"s3"}, "covered_by": "s1", "reason": "twice"}},
		}}, nil
	}
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	s := it.scope(t, "bosun", "")
	if c := s.change(t, "drop"); !slices.Equal(c.Saved, []string{savedFact}) {
		t.Fatalf("drop names %q, want one copy", c.Saved)
	}

	r.mustAccept(it.ID, plansOf(s), nil)

	got := r.fileLines(r.notesFile("bosun", ""))
	slices.Sort(got)
	want := []string{savedFact, oldPort, "- 2026-11-10 (Saltpaw): tests need tmux"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestAMergeOfSavedNotesAloneKeepsTheNewestOnesDateAndShip(t *testing.T) {
	r := newPlanRig(t)
	writeFile(t, r.notesFile("bosun", ""),
		"- 2026-09-20 (run-new): the build uses make\n- 2026-09-01 (run-old): make builds it\n")
	r.merging("make builds everything", false, "the build uses make", "make builds it")
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()

	r.mustAccept(it.ID, plansOf(it.scope(t, "bosun", "")), nil)

	got := r.fileLines(r.notesFile("bosun", ""))
	slices.Sort(got)
	want := []string{"- 2026-09-20 (run-new): make builds everything", "- 2026-11-10 (Saltpaw): tests need tmux"}
	if !slices.Equal(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestAMergedLineNamesTheFirstShipAndTheRecordKeepsEveryShipAndOldLine(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	merged := "tests need tmux and a socket directory"
	r.merging(merged, false, "tests need tmux", "tmux needs a socket directory")
	r.propose(proposed("bosun", "", "tests need tmux"))
	later := r.run()
	later.RunDate = "2026-11-12"
	endRun(t, later, proposed("bosun", "", "tmux needs a socket directory"))
	r.quiet()
	it := r.view()

	r.mustAccept(it.ID, plansOf(it.scope(t, "bosun", "")), nil)

	line := "- 2026-11-10 (Saltpaw): " + merged
	r.wantRawNotes("bosun", "", savedFact+"\n"+line+"\n")

	record := filepath.Join(r.home, "crew-changes", "work", it.ID+".json")
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("no change record: %v", err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(stringsIn(doc), "\x00")
	for _, want := range []string{"Saltpaw", later.Ship, savedFact + "\n", savedFact + "\n" + line + "\n", "tmux needs a socket directory"} {
		if !strings.Contains(all, want) {
			t.Errorf("record %s lacks %q", b, want)
		}
	}

	// A later plan over the written line still knows both ships.
	third := "the socket directory is short"
	r.merging("tests need tmux with a short socket directory", false, merged, third)
	r.propose(proposed("bosun", "", third))
	r.quiet()
	c := r.view().scope(t, "bosun", "").change(t, "combine")
	got := slices.Clone(c.Ships)
	slices.Sort(got)
	want := []string{"Saltpaw", later.Ship, "Kelp"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("ships of the later change = %v, want %v", got, want)
	}
}

func stringsIn(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, e := range v {
			out = append(out, stringsIn(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for k, e := range v {
			out = append(append(out, k), stringsIn(e)...)
		}
		return out
	}
	return nil
}

func wantStale(t *testing.T, code int, body map[string]any, ids ...string) {
	t.Helper()
	var got []string
	list, _ := body["stale"].([]any)
	for _, e := range list {
		s, _ := e.(string)
		got = append(got, s)
	}
	if msg, _ := body["error"].(string); code != 409 || msg == "" || !slices.Equal(got, ids) {
		t.Errorf("accept = %d %v, want 409 with stale %v", code, body, ids)
	}
}

func TestAcceptingAPlanMadeBeforeAChangeIsRefusedWholeAndPlansThatScopeAgain(t *testing.T) {
	edited := strings.Replace(handKept, "the port is fixed", "the port is 7777", 1)
	for name, c := range map[string]struct {
		change func(*planRig)
		want   string
	}{
		"a new proposal": {func(r *planRig) { r.propose(proposed("bosun", "", "the gate is make check")) }, handKept},
		"a hand edit":    {func(r *planRig) { writeFile(r.t, r.notesFile("bosun", ""), edited) }, edited},
		"a Crew page edit": {func(r *planRig) {
			if err := crewapi.ApplyNotes(r.home, "work", []crewapi.NoteWrite{{Member: "bosun", Line: oldNinja}}); err != nil {
				r.t.Fatal(err)
			}
		}, handKept + oldNinja + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)
			stale, current := it.scope(t, "bosun", ""), it.scope(t, "bosun", "acme/widgets")
			c.change(r)

			code, body := r.accept(it.ID, plansOf(stale, current), nil)

			wantStale(t, code, body, stale.ID)
			r.wantRawNotes("bosun", "", c.want)
			r.wantRawNotes("bosun", "acme/widgets", "(no file)")
			r.assertUnanswered(it.ID)
			if recs := r.crewNoteRecords(); len(recs) != 0 {
				t.Errorf("records = %v", recs)
			}
			// No quiet time: the refusal asks for the new plan at once.
			r.check()
			if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
				t.Errorf("model calls = %v, want only the stale scope", got)
			}
			now := r.view()
			if s := now.scope(t, "bosun", ""); s.State != "ready" || s.Plan == stale.Plan {
				t.Errorf("stale scope = %q %q, want a new plan", s.State, s.Plan)
			}
			if s := now.scope(t, "bosun", "acme/widgets"); s.State != "ready" || s.Plan != current.Plan {
				t.Errorf("current scope = %q %q, want its plan kept", s.State, s.Plan)
			}
		})
	}
}

func onSwap(t *testing.T, during func()) {
	t.Helper()
	old := *inbox.BeforeCrewSwap
	t.Cleanup(func() { *inbox.BeforeCrewSwap = old })
	*inbox.BeforeCrewSwap = func(string) {
		*inbox.BeforeCrewSwap = old
		during()
	}
}

func TestAWriteThatLandsBetweenTheCheckAndTheWriteRefusesTheAccept(t *testing.T) {
	r, it := twoScopesPlanned(t)
	fleet, repo := it.scope(t, "bosun", ""), it.scope(t, "bosun", "acme/widgets")
	raced := handKept + oldNinja + "\n"
	onSwap(t, func() { writeFile(t, r.notesFile("bosun", ""), raced) })

	code, body := r.accept(it.ID, plansOf(fleet, repo), nil)

	wantStale(t, code, body, fleet.ID)
	r.wantRawNotes("bosun", "", raced)
	r.wantRawNotes("bosun", "acme/widgets", "(no file)")
	r.assertUnanswered(it.ID)
	r.check()
	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want the raced scope planned again", got)
	}
}

func TestAPlanRevisionThatIsNotTheScopesIsStale(t *testing.T) {
	r, it := twoScopesPlanned(t)
	s := it.scope(t, "bosun", "")

	code, body := r.accept(it.ID, map[string]any{s.ID: "not-the-revision"}, nil)

	wantStale(t, code, body, s.ID)
	r.wantRawNotes("bosun", "", handKept)
}

func TestAScopeStillWorkingCannotBeAccepted(t *testing.T) {
	r, it := twoScopesPlanned(t)
	s := it.scope(t, "bosun", "")
	r.propose(proposed("bosun", "", "the gate is make check"))
	working := r.view().scope(t, "bosun", "")
	if working.State != "working" {
		t.Fatalf("state = %q", working.State)
	}

	code, body := r.accept(it.ID, map[string]any{s.ID: working.Plan}, nil)

	wantStale(t, code, body, s.ID)
	r.wantRawNotes("bosun", "", handKept)
}

func TestScopesNotNamedKeepTheirNotesAndPlanOnTheOpenItem(t *testing.T) {
	r, it := twoScopesPlanned(t)
	repo := it.scope(t, "bosun", "acme/widgets")

	r.mustAccept(it.ID, plansOf(it.scope(t, "bosun", "")), nil)

	r.wantRawNotes("bosun", "acme/widgets", "(no file)")
	now := r.view()
	if got := now.noteIDs(); len(got) != 1 || !strings.Contains(got[0], "the map lives in docs") {
		t.Errorf("open notes = %q, want the repo proposal alone", got)
	}
	left := now.scope(t, "bosun", "acme/widgets")
	if left.State != "ready" || left.Plan != repo.Plan || left.ID != repo.ID || len(now.CrewNotes.Scopes) != 1 {
		t.Errorf("scopes = %+v, want the repo scope as it was, %q", now.CrewNotes.Scopes, repo.Plan)
	}
	r.check()
	if got := r.judge.made(); len(got) != 0 {
		t.Errorf("model calls = %v, want none for a scope that did not change", got)
	}
}

func TestAcceptRefusesAChoiceItCannotTakeAndWritesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		id     string // "" for the add change
		choice map[string]any
	}{
		"an unknown change":   {"no-such-change", map[string]any{"leave_out": true}},
		"a blank edit":        {"", map[string]any{"note": "  "}},
		"two lines":           {"", map[string]any{"note": "one\ntwo"}},
		"a hidden character":  {"", map[string]any{"note": "safe\u202eevil"}},
		"too long":            {"", map[string]any{"note": strings.Repeat("a", crewapi.MaxNoteText+1)}},
		"left out and edited": {"", map[string]any{"leave_out": true, "note": "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)
			s := it.scope(t, "bosun", "")
			id := c.id
			if id == "" {
				id = s.change(t, "add").ID
			}

			code, body := r.accept(it.ID, plansOf(it.CrewNotes.Scopes...), map[string]any{id: c.choice})

			msg, _ := json.Marshal(body)
			if code != 400 || !strings.Contains(string(msg), id) {
				t.Errorf("accept = %d %s, want it refused naming change %s", code, msg, id)
			}
			reason, _ := body["reason"].(string)
			if c.id == "" && (body["change"] != id || reason == "" || strings.Contains(reason, id)) {
				t.Errorf("accept = %s, want the change and its reason as fields", msg)
			}
			r.wantRawNotes("bosun", "", handKept)
			r.wantRawNotes("bosun", "acme/widgets", "(no file)")
			r.assertUnanswered(it.ID)
		})
	}
}

func TestAcceptRefusesARequestThatNamesNoScopeOfTheItem(t *testing.T) {
	for name, plans := range map[string]map[string]any{
		"no scopes":        {},
		"an unknown scope": {"no-such-scope": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)

			code, body := r.accept(it.ID, plans, nil)

			if code != 400 {
				t.Errorf("accept = %d %v, want it refused", code, body)
			}
			r.wantRawNotes("bosun", "", handKept)
			r.assertUnanswered(it.ID)
		})
	}
}

func TestAcceptingTwiceOrForAFleetThatIsGoneIsRefused(t *testing.T) {
	t.Run("twice", func(t *testing.T) {
		r, it := twoScopesPlanned(t)
		plans := plansOf(it.scope(t, "bosun", ""))
		r.mustAccept(it.ID, plans, nil)
		after := readRaw(t, r.notesFile("bosun", ""))

		if code, body := r.accept(it.ID, plans, nil); code != 409 {
			t.Errorf("second accept = %d %v, want 409", code, body)
		}
		r.wantRawNotes("bosun", "", after)
	})
	t.Run("fleet gone", func(t *testing.T) {
		r, it := twoScopesPlanned(t)
		r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }

		if code, body := r.accept(it.ID, plansOf(it.CrewNotes.Scopes...), nil); code != 409 {
			t.Errorf("accept = %d %v, want 409", code, body)
		}
		r.wantRawNotes("bosun", "", handKept)
		r.assertUnanswered(it.ID)
	})
}

func TestAWriteFailureLeavesEveryScopeAndTheItemAsTheyWere(t *testing.T) {
	testexe.NeedFileModes(t)
	r, it := twoScopesPlanned(t)
	dir := filepath.Dir(r.notesFile("bosun", "acme/widgets"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	testexe.ChmodDir(dir, 0o500)
	t.Cleanup(func() { testexe.ChmodDir(dir, 0o700) })

	code, body := r.accept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)

	if code != 500 {
		t.Errorf("accept = %d %v, want 500", code, body)
	}
	r.wantRawNotes("bosun", "", handKept)
	r.assertUnanswered(it.ID)

	testexe.ChmodDir(dir, 0o700)
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
}

func TestUndoPutsEveryFileBackAndTheProposalsBackOnTheOpenItem(t *testing.T) {
	r, it := twoScopesPlanned(t)
	waiting := it.noteIDs()
	s := it.scope(t, "bosun", "")
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), map[string]any{s.change(t, "add").ID: map[string]any{"leave_out": true}})

	r.mustUndo(it.ID)

	r.wantRawNotes("bosun", "", handKept)
	r.wantRawNotes("bosun", "acme/widgets", "(no file)")
	if got := idTexts(r.view().noteIDs()); !slices.Equal(got, idTexts(waiting)) {
		t.Errorf("open notes = %q, want the ids and texts of %q", got, waiting)
	}
	undone := 0
	for _, rec := range r.crewNoteRecords() {
		if rec["event"] == "crew_note_undone" {
			undone++
		}
	}
	if undone != 3 {
		t.Errorf("records = %v, want one crew_note_undone per proposal", r.crewNoteRecords())
	}
	// They are planned again and can be accepted again.
	r.quiet()
	if got := r.view().noteIDs(); !slices.Equal(got, waiting) {
		t.Errorf("open notes = %q, want %q as before the accept", got, waiting)
	}
	now := r.view()
	r.mustAccept(now.ID, plansOf(now.CrewNotes.Scopes...), nil)
}

func TestUndoWorksOnce(t *testing.T) {
	r, it := twoScopesPlanned(t)
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
	r.mustUndo(it.ID)
	written := len(r.crewNoteRecords())

	code, body := r.undo(it.ID)

	if code != 409 {
		t.Errorf("second undo = %d %v, want 409", code, body)
	}
	r.wantRawNotes("bosun", "", handKept)
	if got := r.view().noteIDs(); len(got) != 3 || len(r.crewNoteRecords()) != written {
		t.Errorf("notes %q and %d records, want nothing added", got, len(r.crewNoteRecords()))
	}
}

func TestUndoAddsTheProposalsBackToTheItemALaterReportOpened(t *testing.T) {
	r, it := twoScopesPlanned(t)
	waiting := it.noteIDs()
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
	r.propose(proposed("lookout", "", "reviews start with the diff"))
	later := r.view().noteIDs()
	// A service restarted since the accept undoes it the same.
	s := &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet}
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r.wire(s)
	r.s, r.srv = s, srv
	s.CheckCrewQueue(context.Background())

	r.mustUndo(it.ID)

	// The later note's status may move as it is planned; ids and texts must not.
	want := idTexts(slices.Concat(waiting, later))
	if got := idTexts(r.view().noteIDs()); !slices.Equal(got, want) {
		t.Errorf("open notes = %q, want %q", got, want)
	}
}

// idTexts drops the status that ends each of noteIDs.
func idTexts(notes []string) []string {
	out := []string{}
	for _, n := range notes {
		out = append(out, n[:strings.LastIndex(n, " ")])
	}
	slices.Sort(out)
	return out
}

func TestUndoIsRefusedWhenAScopeChangedSinceTheAccept(t *testing.T) {
	for name, race := range map[string]bool{"before the request": false, "between the check and the write": true} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)
			r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
			accepted := readRaw(t, r.notesFile("bosun", ""))
			repo := r.notesFile("bosun", "acme/widgets")
			changed := readRaw(t, repo) + oldNinja + "\n"
			if race {
				onSwap(t, func() { writeFile(t, repo, changed) })
			} else {
				writeFile(t, repo, changed)
			}

			code, body := r.undo(it.ID)

			if msg, _ := body["error"].(string); code != 409 || !strings.Contains(msg, "bosun") || !strings.Contains(msg, "acme/widgets") {
				t.Errorf("undo = %d %v, want 409 naming the scope that changed", code, body)
			}
			r.wantRawNotes("bosun", "", accepted)
			r.wantRawNotes("bosun", "acme/widgets", changed)
			if got := r.openItems(); len(got) != 0 {
				t.Errorf("open items = %v, want no proposal brought back", got)
			}
		})
	}
}

func TestUndoNeedsAnAcceptAndItsFleet(t *testing.T) {
	t.Run("never accepted", func(t *testing.T) {
		r, it := twoScopesPlanned(t)
		if code, body := r.undo(it.ID); body["error"] == nil || code != 409 {
			t.Errorf("undo = %d %v, want it refused", code, body)
		}
		r.wantRawNotes("bosun", "", handKept)
	})
	t.Run("fleet gone", func(t *testing.T) {
		r, it := twoScopesPlanned(t)
		r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
		accepted := readRaw(t, r.notesFile("bosun", ""))
		r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }

		if code, body := r.undo(it.ID); code != 409 {
			t.Errorf("undo = %d %v, want 409", code, body)
		}
		r.wantRawNotes("bosun", "", accepted)
	})
}
