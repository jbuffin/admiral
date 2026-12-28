package crewapi_test

// A replacement makes room in a scope.

import (
	"errors"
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
