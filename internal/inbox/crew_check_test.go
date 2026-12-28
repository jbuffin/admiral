package inbox_test

// Helpers that end runs proposing crew notes and have the job plan them.

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

// writeRun ends one run of ship, has the job plan it, and returns the fleet's open crew notes item with its id.
func writeRun(t *testing.T, r *crewRig, ship, session string, notes ...any) (map[string]any, string) {
	t.Helper()
	// Each run is later than the last, so which of two waits on the other never hangs on an id.
	r.runs++
	at := time.Date(2026, 11, 20, 9, r.runs, 0, 0, time.UTC)
	_, id := queueRun(t, r, ship, session, at, notes...)
	r.s.CheckCrewQueue(context.Background())
	return readItem(t, r.home, id), id
}

// queueRun ends a run of ship at at, leaving its proposals to be planned.
func queueRun(t *testing.T, r *crewRig, ship, session string, at time.Time, notes ...any) (map[string]any, string) {
	t.Helper()
	run := crewRun(r.home)
	run.Ship, run.Session = ship, session
	run.Now = func() time.Time { return at }
	return queueCrewRun(t, run, notes...)
}

func queueCrewRun(t *testing.T, run inbox.CrewRun, notes ...any) (map[string]any, string) {
	t.Helper()
	endRun(t, run, notes...)
	it, id := openItemOf(t, run.Home, run.FleetKey)
	return it, id
}

func readItem(t *testing.T, home, id string) map[string]any {
	t.Helper()
	for _, it := range crewItems(t, home)["crew_notes"] {
		if it["id"] == id {
			return it
		}
	}
	t.Fatalf("no item %s was written", id)
	return nil
}

func proposed(member, repo, text string) map[string]any {
	scope := "fleet"
	if repo != "" {
		scope = "repo"
	}
	return noteOf(member, "implementer", scope, repo, text, nil, false)
}
