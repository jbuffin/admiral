package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sprintAdHoc(name, run string) string {
	return "---\nname: " + name + "\nrole: scout\nbased-on: implementer\npick-me-when: a run needs a map\nad-hoc: true\nad-hoc-run: \"" + run + "\"\n---\n\nMap it.\n"
}

// A Commodore run's crew proposals become Inbox items, and the fleet's crew files change only on an answer.
func TestCrewItemsFromAReportAreWrittenToTheFleetOnlyWhenAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cueFleets(map[string][]string{"f": {"hook working", "wait go", "exit 0"}})
	w.start()
	ship := w.launchIn("f", "claude", "crewrepo")
	rec := w.record(ship.Session)
	crewDir := rec.env["ADMIRAL_CREW_DIR"]
	if crewDir == "" {
		t.Fatal("the ship's env has no ADMIRAL_CREW_DIR")
	}
	const runID = "e2e-run-1"
	adHoc := filepath.Join(crewDir, "ad-hoc")
	if err := os.MkdirAll(adHoc, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scout", "mapper"} {
		if err := os.WriteFile(filepath.Join(adHoc, name+".md"), []byte(sprintAdHoc(name, runID)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	note := func(member, scope, repo, text string, adHoc bool) map[string]any {
		var r any
		if repo != "" {
			r = repo
		}
		return map[string]any{"member": member, "role": "implementer", "scope": scope, "repo": r, "note": text, "replaces": nil, "ad-hoc": adHoc}
	}
	report, _ := json.Marshal(map[string]any{"version": 2, "result": "done", "why": "ok",
		"cast": []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}, map[string]any{"member": "mapper", "role": "scout", "ad_hoc": true}},
		"notes": []any{
			note("bosun", "fleet", "", "the build needs make", false),
			note("scout", "repo", "acme/widgets", "the map lives in docs", true),
		}})
	reportPath, _ := shipPaths(rec)
	if err := os.WriteFile(reportPath, report, 0o600); err != nil {
		t.Fatal(err)
	}
	w.touch(ship.Session, "go")
	w.waitEvent(ship.Session, "ended", 1)

	var notesID, scoutID, mapperID string
	eventually(t, "GET /api/inbox listing the crew items", func() (bool, string) {
		for _, it := range w.in.inbox(t) {
			switch {
			case it.Kind == "crew_notes":
				notesID = it.ID
			case it.Kind == "crew_member" && strings.Contains(it.Title, "scout"):
				scoutID = it.ID
			case it.Kind == "crew_member" && strings.Contains(it.Title, "mapper"):
				mapperID = it.ID
			}
		}
		// A proposal still processing takes no decision.
		notes := w.crewNotesOf(t)
		return notesID != "" && scoutID != "" && mapperID != "" && allChecked(notes), fmt.Sprintf("notes %q %+v scout %q mapper %q", notesID, notes, scoutID, mapperID)
	})
	holdThat(t, "the fleet's crew memory was written before any answer", func() bool {
		_, err := os.Stat(filepath.Join(crewDir, "memory"))
		return os.IsNotExist(err) && exists(filepath.Join(adHoc, "scout.md")) && !exists(filepath.Join(crewDir, "scout.md"))
	})

	if code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+scoutID+"/crew-member", map[string]any{"decision": "keep"}); code != 200 {
		t.Fatalf("keep = %d: %s", code, body)
	}
	if !exists(filepath.Join(crewDir, "scout.md")) || exists(filepath.Join(adHoc, "scout.md")) {
		t.Errorf("keeping scout left scout.md missing or the ad hoc file in place")
	}
	if b, _ := os.ReadFile(filepath.Join(crewDir, "scout.md")); strings.Contains(string(b), "ad-hoc") {
		t.Errorf("scout.md still has ad-hoc lines: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(crewDir, "memory", "scout", "repos", "acme", "widgets.md")); !strings.Contains(string(b), "the map lives in docs") {
		t.Errorf("scout's note was not written: %q", b)
	}

	if code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+mapperID+"/crew-member", map[string]any{"decision": "drop"}); code != 200 {
		t.Fatalf("drop = %d: %s", code, body)
	}
	if exists(filepath.Join(adHoc, "mapper.md")) || exists(filepath.Join(crewDir, "mapper.md")) {
		t.Errorf("dropping mapper left a file behind")
	}
	if exists(filepath.Join(crewDir, "memory", "bosun")) {
		t.Errorf("bosun's note was written although its item is unanswered")
	}

	if code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+notesID+"/crew-notes", map[string]any{"notes": map[string]any{"n1": map[string]any{"decision": "keep"}}}); code != 200 {
		t.Fatalf("keep notes = %d: %s", code, body)
	}
	if b, _ := os.ReadFile(filepath.Join(crewDir, "memory", "bosun", "fleet.md")); !strings.Contains(string(b), "the build needs make") {
		t.Errorf("bosun's note was not written after Keep: %q", b)
	}
}

// Two ships' proposals join one open item for the fleet, one answer saves them, and a later run opens a new item.
func TestOneCrewItemGathersTheProposalsOfEveryShipUntilItIsAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cueFleets(map[string][]string{"f": {"hook working", "wait go", "exit 0"}})
	w.start()

	type source struct {
		Ship    string `json:"ship"`
		RunDate string `json:"run_date"`
	}
	type proposal struct {
		ID      string   `json:"id"`
		Note    string   `json:"note"`
		Sources []source `json:"sources"`
	}
	type crewNotes struct {
		ID        string
		CrewNotes struct {
			Opened string     `json:"opened"`
			Notes  []proposal `json:"notes"`
		} `json:"crew_notes"`
		Kind string `json:"kind"`
	}
	openItems := func() []crewNotes {
		t.Helper()
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/inbox", nil)
		var list struct {
			Items []crewNotes `json:"items"`
		}
		if err := json.Unmarshal([]byte(body), &list); code != 200 || err != nil {
			t.Fatalf("GET /api/inbox = %d %v: %s", code, err, body)
		}
		var out []crewNotes
		for _, it := range list.Items {
			if it.Kind == "crew_notes" {
				out = append(out, it)
			}
		}
		return out
	}
	waitProposals := func(n int) crewNotes {
		t.Helper()
		var got crewNotes
		eventually(t, fmt.Sprintf("one open crew notes item with %d proposals", n), func() (bool, string) {
			items := openItems()
			// A proposal still processing takes no decision.
			notes := w.crewNotesOf(t)
			if len(items) != 1 || len(items[0].CrewNotes.Notes) != n || !allChecked(notes) {
				return false, fmt.Sprintf("%+v %+v", items, notes)
			}
			got = items[0]
			return true, ""
		})
		return got
	}
	var crewDir string
	end := func(repo string, texts ...string) shipJSON {
		t.Helper()
		ship := w.launchIn("f", "claude", repo)
		rec := w.record(ship.Session)
		crewDir = rec.env["ADMIRAL_CREW_DIR"]
		var notes []any
		for _, text := range texts {
			notes = append(notes, map[string]any{"member": "bosun", "role": "implementer", "scope": "fleet", "repo": nil, "note": text, "replaces": nil, "ad-hoc": false})
		}
		report, _ := json.Marshal(map[string]any{"version": 2, "result": "done", "why": "ok", "cast": []any{}, "notes": notes})
		reportPath, _ := shipPaths(rec)
		if err := os.WriteFile(reportPath, report, 0o600); err != nil {
			t.Fatal(err)
		}
		w.touch(ship.Session, "go")
		w.waitEvent(ship.Session, "ended", 1)
		return ship
	}

	first := end("crewone", "the build needs make", "the first ship saw this")
	waitProposals(2)
	second := end("crewtwo", "the build needs make", "the second ship saw this")
	item := waitProposals(3)
	if item.CrewNotes.Opened == "" {
		t.Error("the open item has no opened time")
	}

	date := ""
	answer := map[string]any{}
	want := map[string][]string{
		"the build needs make":     {first.Session, second.Session},
		"the first ship saw this":  {first.Session},
		"the second ship saw this": {second.Session},
	}
	for _, p := range item.CrewNotes.Notes {
		var from []string
		for _, s := range p.Sources {
			from = append(from, s.Ship)
		}
		if strings.Join(from, " ") != strings.Join(want[p.Note], " ") {
			t.Errorf("%q has sources %v, want %v", p.Note, from, want[p.Note])
		}
		if date == "" && len(p.Sources) > 0 {
			date = p.Sources[0].RunDate
		}
		answer[p.ID] = map[string]any{"decision": "keep"}
	}

	if code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/inbox/_admiral/"+item.ID+"/crew-notes", map[string]any{"notes": answer}); code != 200 {
		t.Fatalf("answer = %d: %s", code, body)
	}
	saved, err := os.ReadFile(filepath.Join(crewDir, "memory", "bosun", "fleet.md"))
	if err != nil {
		t.Fatal(err)
	}
	for text, ships := range want {
		line := fmt.Sprintf("- %s (%s): %s\n", date, ships[0], text)
		if !strings.Contains(string(saved), line) {
			t.Errorf("fleet.md has no line %q:\n%s", line, saved)
		}
	}
	if n := strings.Count(string(saved), "the build needs make"); n != 1 {
		t.Errorf("the shared fact was saved %d times:\n%s", n, saved)
	}

	end("crewthree", "the third ship saw this")
	if next := waitProposals(1); next.ID == item.ID {
		t.Errorf("a run after the answer joined the answered item %s", item.ID)
	}
}
