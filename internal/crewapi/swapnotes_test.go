// Tests of the all-or-none, byte-exact swap of crew note files that accepting and undoing a merge plan use.
package crewapi_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	swapFleetText = "# Notes\n\nkept by hand\r\n- 2026-09-01 (run-old): make builds it\r\n- not quite a note\n\n\n- 2026-09-02 (run-old): no newline at the end"
	swapRepoText  = "- 2026-09-03 (run-old): tests need tmux\n"
)

func text(s string) *string { return &s }

func (f *fixture) writeRaw(path, content string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) fleetPath(member string) string {
	return filepath.Join(f.memDir(), member, "fleet.md")
}

func (f *fixture) repoPath(member string) string {
	return filepath.Join(f.memDir(), member, "repos", "acme", "widgets.md")
}

func wantRaw(t *testing.T, path string, want *string) {
	t.Helper()
	b, err := os.ReadFile(path)
	switch {
	case want == nil && !errors.Is(err, os.ErrNotExist):
		t.Errorf("%s = %q %v, want no file", path, b, err)
	case want != nil && (err != nil || string(b) != *want):
		t.Errorf("%s = %q %v, want %q", path, b, err, *want)
	}
}

func twoScopes(from1, to1, from2, to2 *string) []crewapi.NoteSwap {
	return []crewapi.NoteSwap{
		{Member: "bosun", From: from1, To: to1},
		{Member: "lookout", Repo: "acme/widgets", From: from2, To: to2},
	}
}

func TestSwappingNotesWritesEveryScopeExactlyAndBack(t *testing.T) {
	f := newFixture(t)
	f.writeRaw(f.fleetPath("bosun"), swapFleetText)
	f.writeRaw(f.repoPath("lookout"), swapRepoText)
	newFleet, newRepo := "# Notes\n\nkept by hand\r\n- 2026-11-10 (Saltpaw): new", "- a\r\n- b\r\n"

	if err := crewapi.SwapNotes(f.home, "work", twoScopes(text(swapFleetText), &newFleet, text(swapRepoText), &newRepo)); err != nil {
		t.Fatal(err)
	}
	wantRaw(t, f.fleetPath("bosun"), &newFleet)
	wantRaw(t, f.repoPath("lookout"), &newRepo)

	if err := crewapi.SwapNotes(f.home, "work", twoScopes(&newFleet, text(swapFleetText), &newRepo, text(swapRepoText))); err != nil {
		t.Fatal(err)
	}
	wantRaw(t, f.fleetPath("bosun"), text(swapFleetText))
	wantRaw(t, f.repoPath("lookout"), text(swapRepoText))
}

func TestSwappingNotesTellsNoFileFromAnEmptyOne(t *testing.T) {
	f := newFixture(t)
	empty, one := "", "- one\n"

	if err := crewapi.SwapNotes(f.home, "work", twoScopes(nil, &one, nil, &empty)); err != nil {
		t.Fatal(err)
	}
	wantRaw(t, f.fleetPath("bosun"), &one)
	wantRaw(t, f.repoPath("lookout"), &empty)

	if err := crewapi.SwapNotes(f.home, "work", twoScopes(&one, nil, &empty, nil)); err != nil {
		t.Fatal(err)
	}
	wantRaw(t, f.fleetPath("bosun"), nil)
	wantRaw(t, f.repoPath("lookout"), nil)
}

func TestSwappingNotesIsRefusedWholeWhenAnyScopeReadsDifferently(t *testing.T) {
	for name, c := range map[string]struct {
		from1, from2 *string
		want         []int
	}{
		"one byte differs":          {text(swapFleetText), text(swapRepoText + "\n"), []int{1}},
		"expected no file":          {nil, text(swapRepoText), []int{0}},
		"expected an empty file":    {text(swapFleetText), text(""), []int{1}},
		"both scopes are different": {text("x"), text("y"), []int{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.writeRaw(f.fleetPath("bosun"), swapFleetText)
			f.writeRaw(f.repoPath("lookout"), swapRepoText)

			err := crewapi.SwapNotes(f.home, "work", twoScopes(c.from1, text("- new\n"), c.from2, text("- new too\n")))

			var changed *crewapi.NotesChangedError
			if !errors.As(err, &changed) || !slices.Equal(changed.Scopes, c.want) {
				t.Errorf("error = %v, want scopes %v changed", err, c.want)
			}
			wantRaw(t, f.fleetPath("bosun"), text(swapFleetText))
			wantRaw(t, f.repoPath("lookout"), text(swapRepoText))
		})
	}
}

func TestAWriteFailurePartWayThroughASwapPutsEveryScopeBack(t *testing.T) {
	testexe.NeedFileModes(t)
	f := newFixture(t)
	f.writeRaw(f.fleetPath("bosun"), swapFleetText)
	f.writeRaw(f.repoPath("lookout"), swapRepoText)
	testexe.ChmodDir(filepath.Dir(f.repoPath("lookout")), 0o500)
	t.Cleanup(func() { testexe.ChmodDir(filepath.Dir(f.repoPath("lookout")), 0o700) })

	err := crewapi.SwapNotes(f.home, "work", twoScopes(text(swapFleetText), text("- new\n"), text(swapRepoText), text("- new too\n")))

	var changed *crewapi.NotesChangedError
	if err == nil || errors.As(err, &changed) {
		t.Errorf("error = %v, want the write failure", err)
	}
	wantRaw(t, f.fleetPath("bosun"), text(swapFleetText))
	wantRaw(t, f.repoPath("lookout"), text(swapRepoText))

	testexe.ChmodDir(filepath.Dir(f.repoPath("lookout")), 0o700)
	if err := crewapi.SwapNotes(f.home, "work", twoScopes(text(swapFleetText), text("- new\n"), text(swapRepoText), text("- new too\n"))); err != nil {
		t.Errorf("the same swap once writable = %v", err)
	}
}

const swapCrashHome = "ADMIRAL_TEST_SWAP_CRASH_HOME"

// TestSwapCrashChild is the process the crash test kills; run alone it does nothing.
func TestSwapCrashChild(t *testing.T) {
	home := os.Getenv(swapCrashHome)
	if home == "" {
		return
	}
	*crewapi.AfterNoteSwapWrite = func(int) { os.Exit(3) }
	err := crewapi.SwapNotes(home, "work", twoScopes(text(swapFleetText), text("- new\n"), text(swapRepoText), nil))
	t.Fatalf("the swap returned without dying after a write: %v", err)
}

func TestAProcessKilledPartWayThroughASwapLeavesAllScopesOrNoneAfterRecovery(t *testing.T) {
	f := newFixture(t)
	f.writeRaw(f.fleetPath("bosun"), swapFleetText)
	f.writeRaw(f.repoPath("lookout"), swapRepoText)
	cmd := exec.Command(os.Args[0], "-test.run=^TestSwapCrashChild$")
	cmd.Env = append(os.Environ(), swapCrashHome+"="+f.home)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("child = %v, want it killed after its first write: %s", err, out)
	}

	for range 2 {
		if err := crewapi.RecoverNotes(f.home); err != nil {
			t.Fatal(err)
		}
		fleet, err := os.ReadFile(f.fleetPath("bosun"))
		if err != nil {
			t.Fatal(err)
		}
		switch string(fleet) {
		case swapFleetText:
			wantRaw(t, f.repoPath("lookout"), text(swapRepoText))
		case "- new\n":
			wantRaw(t, f.repoPath("lookout"), nil)
		default:
			t.Errorf("fleet notes = %q, want the text from before or after the swap", fleet)
		}
	}
}

func TestSwappingNotesStaysInsideTheFleetsCrewDirectory(t *testing.T) {
	for name, c := range map[string]struct {
		key  string
		swap crewapi.NoteSwap
	}{
		"a member that climbs out": {"work", crewapi.NoteSwap{Member: "../../x", To: text("- n\n")}},
		"a repo that climbs out":   {"work", crewapi.NoteSwap{Member: "bosun", Repo: "../../../x", To: text("- n\n")}},
		"a fleet that climbs out":  {"../x", crewapi.NoteSwap{Member: "bosun", To: text("- n\n")}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if err := crewapi.SwapNotes(f.home, c.key, []crewapi.NoteSwap{c.swap}); err == nil {
				t.Error("swap succeeded, want it refused")
			}
			found, _ := filepath.Glob(filepath.Join(f.home, "x*"))
			if len(found) != 0 {
				t.Errorf("wrote outside: %v", found)
			}
			if err := crewapi.SwapNotes(f.home, "work", []crewapi.NoteSwap{{Member: "bosun", To: text("- n\n")}}); err != nil {
				t.Errorf("a swap inside the crew directory = %v", err)
			}
		})
	}

	t.Run("a notes file that is a link", func(t *testing.T) {
		f := newFixture(t)
		outside := filepath.Join(t.TempDir(), "outside.md")
		f.writeRaw(outside, swapRepoText)
		f.writeRaw(filepath.Join(f.memDir(), "bosun", "other.md"), "")
		if err := os.Symlink(outside, f.fleetPath("bosun")); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
		err := crewapi.SwapNotes(f.home, "work", []crewapi.NoteSwap{{Member: "bosun", From: text(swapRepoText), To: text("- n\n")}})
		if err == nil {
			t.Error("swap succeeded, want it refused")
		}
		wantRaw(t, outside, text(swapRepoText))
		if err := crewapi.SwapNotes(f.home, "work", []crewapi.NoteSwap{{Member: "lookout", To: text("- n\n")}}); err != nil {
			t.Errorf("a swap of a plain file = %v", err)
		}
	})
}

func TestANoteEditedWhileASwapIsWritingIsKeptAndTheSwapUndone(t *testing.T) {
	f := newFixture(t)
	f.writeRaw(f.fleetPath("bosun"), swapFleetText)
	f.writeRaw(f.repoPath("lookout"), swapRepoText)
	was := *crewapi.AfterNoteSwapWrite
	t.Cleanup(func() { *crewapi.AfterNoteSwapWrite = was })
	*crewapi.AfterNoteSwapWrite = func(i int) {
		if i == 0 {
			f.writeRaw(f.repoPath("lookout"), "- edited by hand\n")
		}
	}

	err := crewapi.SwapNotes(f.home, "work", twoScopes(text(swapFleetText), text("- new\n"), text(swapRepoText), text("- new too\n")))

	var changed *crewapi.NotesChangedError
	if !errors.As(err, &changed) || !slices.Equal(changed.Scopes, []int{1}) {
		t.Errorf("error = %v, want scope 1 changed", err)
	}
	wantRaw(t, f.fleetPath("bosun"), text(swapFleetText))
	wantRaw(t, f.repoPath("lookout"), text("- edited by hand\n"))
}

func TestASwapOfOneFileUnderTwoSpellingsIsRefused(t *testing.T) {
	f := newFixture(t)

	err := crewapi.SwapNotes(f.home, "work", []crewapi.NoteSwap{
		{Member: "bosun", Repo: "acme/widgets", To: text("- one\n")},
		{Member: "bosun", Repo: "Acme/Widgets", To: text("- two\n")},
	})

	var changed *crewapi.NotesChangedError
	if err == nil || errors.As(err, &changed) {
		t.Errorf("error = %v, want the swap refused for good", err)
	}
	wantRaw(t, filepath.Join(f.memDir(), "bosun", "repos", "acme", "widgets.md"), nil)
}

func TestAnUnreadableSwapJournalIsSetAsideAndSwapsGoOn(t *testing.T) {
	for name, journal := range map[string]string{
		"not JSON":             "{half",
		"not a member's scope": `{"key":"work","swaps":[{"member":"../x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.writeRaw(filepath.Join(f.home, "crew-swap.json"), journal)

			if err := crewapi.SwapNotes(f.home, "work", []crewapi.NoteSwap{{Member: "bosun", To: text("- n\n")}}); err != nil {
				t.Fatal(err)
			}

			wantRaw(t, f.fleetPath("bosun"), text("- n\n"))
			kept, err := filepath.Glob(filepath.Join(f.home, "crew-swap.*"))
			if err != nil || len(kept) != 1 {
				t.Fatalf("set aside = %v %v, want one file", kept, err)
			}
			wantRaw(t, kept[0], &journal)
		})
	}
}
