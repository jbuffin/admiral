package inbox_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
)

// crashAt runs do, which stops dead where hook is called, then starts Admiral again twice over the same home.
func (r *planRig) crashAt(hook *func(string), do func()) {
	r.t.Helper()
	was := *hook
	*hook = func(string) { panic("crash") }
	func() {
		defer func() {
			*hook = was
			if recover() != "crash" {
				r.t.Fatal("it did not reach the crash point")
			}
		}()
		do()
	}()
	for range 2 {
		next := &inbox.Service{Home: r.home, Hub: r.s.Hub, Fleet: r.s.Fleet, Outcomes: r.s.Outcomes, Now: r.s.Now}
		if err := next.SettleCrewNotes(); err != nil {
			r.t.Fatal(err)
		}
	}
}

func TestAnAcceptACrashCutShortIsSettledAtStartup(t *testing.T) {
	for name, c := range map[string]struct {
		hook     *func(string)
		answered bool
	}{
		"before the notes were written": {inbox.BeforeCrewSwap, false},
		"after the notes were written":  {inbox.AfterCrewSwap, true},
		"after the item was answered":   {inbox.AfterCrewAnswer, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)
			named := it.scope(t, "bosun", "")
			left := it.scope(t, "bosun", "acme/widgets")

			r.crashAt(c.hook, func() {
				_, _ = r.s.AcceptCrewPlans(it.ID, inbox.AcceptRequest{Plans: map[string]string{named.ID: named.Plan}})
			})

			if !c.answered {
				r.wantRawNotes("bosun", "", handKept)
				r.assertUnanswered(it.ID)
				r.mustAccept(it.ID, plansOf(named), nil)
				return
			}
			if got := readRaw(t, r.notesFile("bosun", "")); got == handKept {
				t.Error("the answered item's notes were not written")
			}
			open := r.view()
			if open.ID == it.ID {
				t.Fatalf("the open item is still %s, want the scope not named on a new one", it.ID)
			}
			if got := open.scope(t, "bosun", "acme/widgets"); got.Plan != left.Plan {
				t.Errorf("moved scope's plan = %q, want %q", got.Plan, left.Plan)
			}
			if got := open.noteIDs(); len(got) != 1 {
				t.Errorf("open notes = %q, want the one proposal of the scope not named", got)
			}
		})
	}
}

func TestAnUndoACrashCutShortIsSettledAtStartup(t *testing.T) {
	for name, c := range map[string]struct {
		hook   *func(string)
		undone bool
	}{
		"before the notes were put back": {inbox.BeforeCrewSwap, false},
		"after the notes were put back":  {inbox.AfterCrewSwap, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := twoScopesPlanned(t)
			waiting := it.noteIDs()
			r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)
			accepted := readRaw(t, r.notesFile("bosun", ""))

			r.crashAt(c.hook, func() { _ = r.s.UndoCrewPlans(it.ID) })

			if !c.undone {
				r.wantRawNotes("bosun", "", accepted)
				r.mustUndo(it.ID)
				return
			}
			r.wantRawNotes("bosun", "", handKept)
			if got := r.view().noteIDs(); !slices.Equal(idTexts(got), idTexts(waiting)) {
				t.Errorf("open notes = %q, want the ids and texts of %q", got, waiting)
			}
			undone := 0
			for _, rec := range r.crewNoteRecords() {
				if rec["event"] == "crew_note_undone" {
					undone++
				}
			}
			if undone != len(waiting) {
				t.Errorf("crew_note_undone records = %d, want %d", undone, len(waiting))
			}
			if code, body := r.undo(it.ID); code != 409 {
				t.Errorf("second undo = %d %v, want 409", code, body)
			}
		})
	}
}

func TestAnUndoInterruptedThenEditedStillGivesItsProposalsBack(t *testing.T) {
	r, it := twoScopesPlanned(t)
	waiting := it.noteIDs()
	r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)

	was := *inbox.AfterCrewSwap
	*inbox.AfterCrewSwap = func(string) {
		for _, repo := range []string{"", "acme/widgets"} {
			writeFile(t, r.notesFile("bosun", repo), "edited by hand\n")
		}
		panic("crash")
	}
	func() {
		defer func() { *inbox.AfterCrewSwap = was; _ = recover() }()
		_ = r.s.UndoCrewPlans(it.ID)
	}()
	if err := r.s.SettleCrewNotes(); err != nil {
		t.Fatal(err)
	}

	if got := r.view().noteIDs(); !slices.Equal(idTexts(got), idTexts(waiting)) {
		t.Errorf("open notes = %q, want the ids and texts of %q", got, waiting)
	}
}

func TestAScopeNotNamedThatCouldNotBeMovedIsMovedByTheCrewLoop(t *testing.T) {
	r, it := twoScopesPlanned(t)
	named := it.scope(t, "bosun", "")
	// A directory where the fleet's crew state goes, so the move after the answer fails.
	var blocked string
	was := *inbox.AfterCrewAnswer
	t.Cleanup(func() { *inbox.AfterCrewAnswer = was })
	*inbox.AfterCrewAnswer = func(string) {
		blocked = filepath.Join(r.home, "crew-overflow", "work.json")
		_ = os.Remove(blocked)
		if err := os.MkdirAll(blocked, 0o700); err != nil {
			t.Error(err)
		}
	}
	r.mustAccept(it.ID, plansOf(named), nil)
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}

	r.quiet()

	if got := r.view().noteIDs(); len(got) != 1 {
		t.Errorf("open notes = %q, want the one proposal of the scope not named", got)
	}
}

func TestAcceptingDropsTheLastLineAndKeepsTheOthersEndings(t *testing.T) {
	for name, end := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			kept := "# Notes" + end + savedFact + end
			writeFile(t, r.notesFile("bosun", ""), kept+oldPort)
			r.judge.reply = func(planCall) (judge.Reply, error) {
				return judge.Reply{Fields: map[string]any{"keep": []any{}, "leave_out": []any{map[string]any{"from": []any{"s2"}, "covered_by": "s1", "reason": "twice"}}}}, nil
			}
			r.tidy()
			r.quiet()
			it := r.view()

			r.mustAccept(it.ID, plansOf(it.CrewNotes.Scopes...), nil)

			r.wantRawNotes("bosun", "", kept)
		})
	}
}
