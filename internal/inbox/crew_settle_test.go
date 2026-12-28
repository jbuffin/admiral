package inbox_test

import (
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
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
		next := &inbox.Service{Home: r.home, Hub: r.s.Hub, Fleet: r.s.Fleet}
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
				_ = r.s.AcceptCrewPlans(it.ID, inbox.AcceptRequest{Plans: map[string]string{named.ID: named.Plan}})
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
			if code, body := r.undo(it.ID); code != 409 {
				t.Errorf("second undo = %d %v, want 409", code, body)
			}
		})
	}
}
