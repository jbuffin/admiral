package inbox

// An answer that lands while a run's proposals are being merged sends them to a new crew notes item.

import (
	"os"
	"path/filepath"
	"testing"
)

func writerRun(t *testing.T, home, ship, note string) {
	t.Helper()
	run := CrewRun{Home: home, FleetKey: "work", Ship: ship, Session: ship, Launched: "2026-11-10T09:00:00Z", RunDate: "2026-11-10",
		Fleets: func(string) (FleetInfo, bool) { return FleetInfo{Key: "work", Name: "Work"}, true }}
	report := `{"version":2,"notes":[{"member":"bosun","role":"implementer","scope":"fleet","note":"` + note + `"}]}`
	if err := WriteCrewItems(run, []byte(report)); err != nil {
		t.Fatal(err)
	}
}

func TestProposalsLandOnANewItemWhenTheOpenOneIsAnsweredJustBeforeTheWrite(t *testing.T) {
	home := t.TempDir()
	writerRun(t, home, "saltpaw", "the build needs make")
	dir := filepath.Join(home, "inbox", AdmiralSession)
	if items := scan(home); len(items) != 1 || items[0].Kind != KindCrewNotes {
		t.Fatalf("after the first run, items = %+v, want its crew notes item", items)
	}
	answered, before := "", []byte(nil)
	beforeCrewNotesWrite = func(dir, id string) {
		beforeCrewNotesWrite = nil
		answered = id
		var err error
		if before, err = os.ReadFile(filepath.Join(dir, id+".json")); err != nil {
			t.Errorf("the writer did not choose the open item: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, answerName(id)), []byte(`{"version":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeCrewNotesWrite = nil })

	writerRun(t, home, "brine", "tests need tmux")

	if answered == "" {
		t.Fatal("the seam never ran")
	}
	var open []Item
	for _, it := range scan(home) { // an answered item is not listed
		if it.Kind == KindCrewNotes {
			open = append(open, it)
		}
	}
	if len(open) != 1 || open[0].ID == answered {
		t.Fatalf("open items = %+v, want one new item", open)
	}
	if o, ok := open[0].CrewObject(); !ok || len(o.Notes) != 1 || o.Notes[0].Note != "tests need tmux" {
		t.Errorf("new item = %+v, want the second run's proposal only", o)
	}
	if after, err := os.ReadFile(filepath.Join(dir, answered+".json")); err != nil || string(after) != string(before) {
		t.Errorf("the answered item changed: %s %v", after, err)
	}
}
