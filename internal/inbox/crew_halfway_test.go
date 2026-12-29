// Tests of what happens to an accept or undo left halfway while Admiral keeps running.
package inbox_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// leftHalfway accepts "tests need tmux" so that the files are written and neither the answer file nor the
// put-back can be, then unblocks both.
func leftHalfway(t *testing.T) (*planRig, accItem) {
	t.Helper()
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	blockers := []string{answerFile(r.home, it.ID), filepath.Join(r.home, "crew-swap.json")}
	was := *inbox.AfterCrewSwap
	t.Cleanup(func() { *inbox.AfterCrewSwap = was })
	*inbox.AfterCrewSwap = func(string) {
		for _, path := range blockers {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if code, body := r.accept(it.ID, plansOf(it.scope(t, "bosun", "")), nil); code == 200 {
		t.Fatalf("accept = %d %v, want it to fail", code, body)
	}
	*inbox.AfterCrewSwap = was
	for _, path := range blockers {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	return r, it
}

// wantSettled checks the accept answered its item with its own proposal, and gives the open item's notes.
func (r *planRig) wantSettled(id string) {
	r.t.Helper()
	raw := readRaw(r.t, answerFile(r.home, id))
	var file struct {
		Notes map[string]struct{ Decision string }
	}
	if err := json.Unmarshal([]byte(raw), &file); err != nil {
		r.t.Fatal(err)
	}
	if len(file.Notes) != 1 || file.Notes["n1"].Decision != "keep" {
		r.t.Errorf("answer = %s, want the accepted proposal alone, kept", raw)
	}
}

func TestProposalsThatJoinAHalfAcceptedItemAreCarriedOn(t *testing.T) {
	r, it := leftHalfway(t)
	r.propose(proposed("bosun", "", "a later ship's fact"))

	r.quiet()

	r.wantSettled(it.ID)
	open := r.view()
	if want := []string{"n2 a later ship's fact"}; open.ID == it.ID || !slices.Equal(open.noteIDs(), want) {
		t.Errorf("open item %s holds %v, want %v on a new one", open.ID, open.noteIDs(), want)
	}
}

func TestARequestOnAHalfAcceptedItemFindsItAnsweredByTheAccept(t *testing.T) {
	for name, request := range map[string]func(*inbox.Service, string) error{
		"accept": func(s *inbox.Service, id string) error {
			_, err := s.AcceptCrewPlans(id, inbox.AcceptRequest{Plans: map[string]string{"bosun": "1"}})
			return err
		},
		"Remove": func(s *inbox.Service, id string) error {
			_, err := s.RemoveItem(inbox.AdmiralSession, id)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, it := leftHalfway(t)

			err := request(r.s, it.ID)

			if !errors.Is(err, inbox.ErrAnswered) {
				t.Errorf("request = %v, want it to find the item answered", err)
			}
			r.wantSettled(it.ID)
			r.mustUndo(it.ID)
		})
	}
}

func TestARequestIsRefusedWhileTheHalfAcceptedItemCannotBeSettled(t *testing.T) {
	r, it := leftHalfway(t)
	// A directory where the notes file is: settling can't tell whether the swap was made.
	notes := r.notesFile("bosun", "")
	for _, err := range []error{os.Rename(notes, notes+".away"), os.Mkdir(notes, 0o700)} {
		if err != nil {
			t.Fatal(err)
		}
	}

	_, err := r.s.RemoveItem(inbox.AdmiralSession, it.ID)

	if err == nil {
		t.Fatal("remove went through, want the settle's error")
	}
	for _, err := range []error{os.Remove(notes), os.Rename(notes+".away", notes)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.s.RemoveItem(inbox.AdmiralSession, it.ID); !errors.Is(err, inbox.ErrAnswered) {
		t.Errorf("remove = %v, want it to find the item answered", err)
	}
	r.wantSettled(it.ID)
}

func TestAnUndoneProposalWaitsAgainThoughItsCopyWasDismissed(t *testing.T) {
	r := newPlanRig(t)
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	it := r.view()
	r.mustAccept(it.ID, plansOf(it.scope(t, "bosun", "")), nil)
	r.propose(proposed("bosun", "", "tests need tmux"), proposed("bosun", "", "the port is fixed"))
	open := r.view()
	dismissAsBefore(t, r.home, open.ID, open.CrewNotes.Notes[0].ID)

	r.mustUndo(it.ID)

	got := r.view().noteIDs()
	if want := "n1 tests need tmux"; !slices.Contains(got, want) || len(got) != 2 {
		t.Errorf("open notes = %v, want %q and the other one", got, want)
	}
}

func TestTheRunningServiceWaitsBeforeSettlingAgain(t *testing.T) {
	r := newPlanRig(t)
	// A swap journal whose file can't be read or written, as a locked or blocked notes file leaves it.
	writeFile(t, filepath.Join(r.home, "crew-swap.json"), `{"key":"work","swaps":[{"member":"bosun","from":null,"to":"x\n"}]}`)
	if err := os.MkdirAll(r.notesFile("bosun", ""), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet, Now: r.clock.now, After: r.clock.after}
	if err := s.SettleCrewNotes(); err == nil {
		t.Fatal("startup settled a journal it could not recover")
	}
	tmuxtest.Go(t, s.Run)

	wait := <-r.clock.waits
	if wait.d != time.Minute {
		t.Fatalf("first wait = %v, want a minute until the next try", wait.d)
	}
	r.clock.advance(time.Minute)
	wait.fire <- r.clock.now()

	if wait = <-r.clock.waits; wait.d != time.Minute {
		t.Errorf("wait after a failed try = %v, want a minute", wait.d)
	}
}

// dismissAsBefore moves a note of an open item to its dismissed rows, as an older Admiral left one.
func dismissAsBefore(t *testing.T, home, item, note string) {
	t.Helper()
	it := readItem(t, home, item)
	obj := it["crew_notes"].(map[string]any)
	var kept, dismissed []any
	for _, n := range obj["notes"].([]any) {
		if n.(map[string]any)["id"] == note {
			dismissed = append(dismissed, n)
		} else {
			kept = append(kept, n)
		}
	}
	obj["notes"], obj["dismissed"] = kept, dismissed
	writeItem(t, shipDir(t, home, inbox.AdmiralSession), item+".json", it)
}

func TestRemovingAnItemListsItsDismissedNotesAsDrops(t *testing.T) {
	r := newCrewRig(t)
	id := "crew-notes-0123456789abcdef"
	r.seed(crewNotesItem(id, "work", "Saltpaw", threeNotes()))
	dismissAsBefore(t, r.home, id, "n1")
	r.s.Refresh()

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}

	ns, _ := answerOf(t, r.home, id)["notes"].(map[string]any)
	if d, _ := ns["n1"].(map[string]any); len(ns) != 3 || d["decision"] != "drop" {
		t.Errorf("answer file notes = %v, want all three, the dismissed one a drop", ns)
	}
}

func TestANoteCarriedOffAnItemWithNoSourcesKeepsThatItemsRun(t *testing.T) {
	r := newPlanRig(t)
	id := "crew-notes-aaaaaaaaaaaaaaaa"
	r.seed(crewNotesItem(id, "work", "Brine", []map[string]any{crewNote("n1", "bosun", "fleet", "", "tests need tmux", nil)}))
	r.migrate()

	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}

	next := r.open().CrewNotes
	want := []inbox.NoteSource{{Run: "aaaaaaaaaaaaaaaa", Ship: "Brine", RunDate: "2026-11-10"}}
	if next.Ship != "Brine" || next.RunDate != "2026-11-10" || len(next.Notes) != 1 || !slices.Equal(next.Notes[0].Sources, want) {
		t.Errorf("new item = %+v, want the note with the removed item's run", next)
	}
}
