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

// The default quiet wait only delays the plan a test waits for.
const crewPlanSoon = "ADMIRAL_CREW_PLAN_QUIET=100ms"

// A ship's proposals show as being worked out while the fleet's model plans them, then as a plan to accept and undo.
func TestAShipsCrewNoteProposalsAreWorkedOutThenAcceptedAndUndone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cueFleets(map[string][]string{"f": {"hook working", "wait go", "exit 0"}})
	w.seedJudge("f", "claude")
	w.extra = append(w.extra, crewPlanSoon)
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

	var id string
	var scopes []plannedScope
	eventually(t, "the model call for the plan", func() (bool, string) {
		id, scopes = w.crewPlanOf(t)
		// The call can start before the Inbox lists the item.
		return exists(started) && len(scopes) > 0, fmt.Sprintf("%+v", scopes)
	})
	if len(scopes) != 1 || scopes[0].State != "working" {
		t.Errorf("the scopes while the model plans = %+v, want one working", scopes)
	}

	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}

	eventually(t, "the plan", func() (bool, string) {
		id, scopes = w.crewPlanOf(t)
		return plannedAll(scopes), fmt.Sprintf("%+v", scopes)
	})
	if len(scopes) != 1 || scopes[0].Before != 1 || scopes[0].After != 2 {
		t.Fatalf("the merge plan = %+v, want one scope going from 1 note to 2", scopes)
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

func plannedAll(scopes []plannedScope) bool {
	for _, sc := range scopes {
		if sc.State != "ready" {
			return false
		}
	}
	return len(scopes) > 0
}

// acceptCrewPlan accepts every scope of the open crew notes item.
func (w *world) acceptCrewPlan(t *testing.T) {
	t.Helper()
	var id string
	var scopes []plannedScope
	eventually(t, "a plan for every scope", func() (bool, string) {
		id, scopes = w.crewPlanOf(t)
		return plannedAll(scopes), fmt.Sprintf("%+v", scopes)
	})
	plans := map[string]string{}
	for _, sc := range scopes {
		plans[sc.ID] = sc.Plan
	}
	if code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+id+"/crew-notes/accept", map[string]any{"plans": plans}); code != 200 {
		t.Fatalf("accept = %d: %s", code, body)
	}
}
