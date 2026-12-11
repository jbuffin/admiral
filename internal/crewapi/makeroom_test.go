package crewapi_test

// Saved-line removal and replacement make room in a scope, in order and all or none.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
)

func fileOf(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

func wantRefusal(t *testing.T, err error, index int, cause error) {
	t.Helper()
	var refused *crewapi.NoteRefusedError
	if !errors.As(err, &refused) || refused.Index != index || !errors.Is(err, cause) {
		t.Fatalf("err = %v, want a refusal of write %d that is %v", err, index, cause)
	}
}

func TestApplyNotesWithASavedLineRemovalFirstMakesRoomInAFullScope(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.repoNotes("bosun", "acme/api", lines(30)...)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{
		{Member: "bosun", Repo: "acme/api", Remove: note(4)},
		{Member: "bosun", Repo: "acme/api", Line: "- " + note(100)},
	})
	if err != nil {
		t.Fatal(err)
	}
	all := lines(30)
	want := append(append(all[:4:4], all[5:]...), "- "+note(100))
	if got := readFile(t, path); got != fileOf(want...) {
		t.Errorf("file = %q, want the fifth line gone and the new note last", got)
	}
}

func TestApplyNotesAppliesWritesInOrderSoARemovalAfterTheNoteIsTooLate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.fleetNotes("bosun", lines(30)...)
	add := crewapi.NoteWrite{Member: "bosun", Line: "- " + note(100)}
	remove := crewapi.NoteWrite{Member: "bosun", Remove: note(4)}
	wantRefusal(t, crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{add, remove}), 0, crewapi.ErrScopeFull)
	if got := readFile(t, path); got != fileOf(lines(30)...) {
		t.Errorf("file = %q, want it unchanged", got)
	}
	if err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{remove, add}); err != nil {
		t.Errorf("the same writes with the removal first = %v, want them saved", err)
	}
}

func TestApplyNotesRefusesARemovalOfALineThatIsGoneAndWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.fleetNotes("bosun", lines(3)...)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{
		{Member: "bosun", Remove: note(1)},
		{Member: "bosun", Remove: note(50)},
	})
	wantRefusal(t, err, 1, crewapi.ErrReplacesMissing)
	if got := readFile(t, path); got != fileOf(lines(3)...) {
		t.Errorf("file = %q, want the removal that matched not applied either", got)
	}
}

func TestApplyNotesRefusesARemovalFromAScopeThatDoesNotExistAndMakesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{{Member: "ghost", Remove: note(1)}})
	wantRefusal(t, err, 0, crewapi.ErrReplacesMissing)
	if _, statErr := os.Stat(filepath.Join(f.memDir(), "ghost")); !os.IsNotExist(statErr) {
		t.Errorf("a directory was made for the member: %v", statErr)
	}
}

func TestApplyNotesRemovesTheOldLineWhenItsReplacementFactIsAlreadySaved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.fleetNotes("bosun", lines(30)...)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{
		{Member: "bosun", Line: "- 2026-11-11 (engineer): fact 9", Replaces: note(4)},
		{Member: "bosun", Line: "- " + note(100)}, // fits only if the replacement freed its slot
	})
	if err != nil {
		t.Fatal(err)
	}
	all := lines(30)
	want := append(append(all[:4:4], all[5:]...), "- "+note(100))
	if got := readFile(t, path); got != fileOf(want...) {
		t.Errorf("file = %q, want the old line gone, the saved fact once and the new note last", got)
	}
}

func TestApplyNotesRefusesAReplacementOfALineThatIsGoneEvenWhenItsFactIsSaved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.fleetNotes("bosun", lines(3)...)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{
		{Member: "bosun", Line: "- 2026-11-11 (engineer): fact 2", Replaces: note(50)},
	})
	wantRefusal(t, err, 0, crewapi.ErrReplacesMissing)
	if got := readFile(t, path); got != fileOf(lines(3)...) {
		t.Errorf("file = %q, want it unchanged", got)
	}
}

func TestApplyNotesReplacingALineWithItsOwnFactRewritesItInPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.fleetNotes("bosun", lines(3)...)
	err := crewapi.ApplyNotes(f.home, "work", []crewapi.NoteWrite{
		{Member: "bosun", Line: "- 2026-11-11 (engineer): fact 1", Replaces: note(1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := lines(3)
	want[1] = "- 2026-11-11 (engineer): fact 1"
	if got := readFile(t, path); got != fileOf(want...) {
		t.Errorf("file = %q, want the line rewritten where it stood, with its fact still saved", got)
	}
}
