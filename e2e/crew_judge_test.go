package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type checkedNote struct {
	Note     string `json:"note"`
	Check    string `json:"check"`
	CheckRef string `json:"check_ref"`
}

// crewNotesOf is the notes of the one crew notes item the Inbox lists.
func (w *world) crewNotesOf(t *testing.T) []checkedNote {
	t.Helper()
	code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/inbox", nil)
	var listed struct {
		Items []struct {
			Kind      string `json:"kind"`
			CrewNotes struct {
				Notes []checkedNote `json:"notes"`
			} `json:"crew_notes"`
		} `json:"items"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &listed) != nil {
		t.Fatalf("GET /api/inbox = %d: %s", code, body)
	}
	for _, it := range listed.Items {
		if it.Kind == "crew_notes" {
			return it.CrewNotes.Notes
		}
	}
	return nil
}

func allChecked(notes []checkedNote) bool {
	for _, n := range notes {
		if n.Check == "processing" {
			return false
		}
	}
	return len(notes) > 0
}

// A ship's proposals show as processing while the fleet's judge reads them, then carry its labels.
func TestAShipsCrewNoteProposalsGoFromProcessingToTheJudgesLabels(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cueFleets(map[string][]string{"f": {"hook working", "wait go", "exit 0"}})
	w.seedJudge("f", "claude")
	w.start()
	ship := w.launchIn("f", "claude", "crewrepo")
	rec := w.record(ship.Session)
	memory := filepath.Join(rec.env["ADMIRAL_CREW_DIR"], "memory", "bosun")
	if rec.env["ADMIRAL_CREW_DIR"] == "" {
		t.Fatal("the ship's env has no ADMIRAL_CREW_DIR")
	}
	if err := os.MkdirAll(memory, 0o700); err != nil {
		t.Fatal(err)
	}
	const saved = "2026-09-01 (run-old): tests need tmux 3"
	if err := os.WriteFile(filepath.Join(memory, "fleet.md"), []byte("- "+saved+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	note := func(text string) map[string]any {
		return map[string]any{"member": "bosun", "role": "implementer", "scope": "fleet", "repo": nil, "note": text, "replaces": nil, "ad-hoc": false}
	}
	report, _ := json.Marshal(map[string]any{"version": 2, "result": "done", "why": "ok",
		"notes": []any{note("tests need tmux 3.4 or later"), note("the build needs make")}})
	reportPath, _ := shipPaths(rec)
	if err := os.WriteFile(reportPath, report, 0o600); err != nil {
		t.Fatal(err)
	}
	hold, started := filepath.Join(w.rec, "crew-check.hold"), filepath.Join(w.rec, "crew-check.started")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(hold) })
	w.touch(ship.Session, "go")

	var notes []checkedNote
	eventually(t, "the judge call, or a check that ended without one", func() (bool, string) {
		notes = w.crewNotesOf(t)
		// The call can start before the Inbox lists the item.
		return exists(started) && len(notes) > 0 || allChecked(notes), fmt.Sprintf("%+v", notes)
	})
	if !exists(started) {
		t.Fatalf("the crew check made no judge call: %+v", notes)
	}
	processing := []checkedNote{
		{Note: "tests need tmux 3.4 or later", Check: "processing"},
		{Note: "the build needs make", Check: "processing"},
	}
	if !reflect.DeepEqual(notes, processing) {
		t.Errorf("notes while the judge reads them = %+v, want %+v", notes, processing)
	}

	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}

	eventually(t, "every proposal checked", func() (bool, string) {
		notes = w.crewNotesOf(t)
		return allChecked(notes), fmt.Sprintf("%+v", notes)
	})
	want := []checkedNote{
		{Note: "tests need tmux 3.4 or later", Check: "extends", CheckRef: saved},
		{Note: "the build needs make", Check: "new"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("checked notes = %+v, want %+v", notes, want)
	}

	id, scopes := w.crewPlanOf(t)
	if len(scopes) != 1 || scopes[0].State != "ready" || scopes[0].Before != 1 || scopes[0].After != 2 {
		t.Fatalf("the merge plan = %+v, want one ready scope going from 1 note to 2", scopes)
	}
	act := func(action string, body any) {
		t.Helper()
		if code, reply := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+id+"/crew-notes/"+action, body); code != 200 {
			t.Fatalf("POST crew-notes/%s = %d: %s", action, code, reply)
		}
	}
	lines := func() []string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(memory, "fleet.md"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}

	act("accept", map[string]any{"plans": map[string]string{scopes[0].ID: scopes[0].Plan}})
	got := lines()
	if len(got) != 2 || !strings.HasSuffix(got[0], "tests need tmux 3.4 or later") || !strings.HasSuffix(got[1], "the build needs make") {
		t.Errorf("notes after accept = %q, want the combined note and the new one", got)
	}
	act("undo", map[string]any{})
	if got := lines(); !reflect.DeepEqual(got, []string{"- " + saved}) {
		t.Errorf("notes after undo = %q, want the one saved before", got)
	}
}

type plannedScope struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Plan   string `json:"plan"`
	Before int    `json:"before"`
	After  int    `json:"after"`
}

// crewPlanOf is the id and merge plan of the one crew notes item the Inbox lists.
func (w *world) crewPlanOf(t *testing.T) (string, []plannedScope) {
	t.Helper()
	code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/inbox", nil)
	var listed struct {
		Items []struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			CrewNotes struct {
				Scopes []plannedScope `json:"scopes"`
			} `json:"crew_notes"`
		} `json:"items"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &listed) != nil {
		t.Fatalf("GET /api/inbox = %d: %s", code, body)
	}
	for _, it := range listed.Items {
		if it.Kind == "crew_notes" {
			return it.ID, it.CrewNotes.Scopes
		}
	}
	return "", nil
}
