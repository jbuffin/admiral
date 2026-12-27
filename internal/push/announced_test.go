package push_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/push"
	"github.com/jbuffin/admiral/internal/ships"
)

// announcements stands for what the panes remember, which outlasts a Watcher.
type announcements map[string]string

func (a announcements) Announced(session, crew, stop string) bool { return a[session+"/"+crew] == stop }
func (a announcements) Announce(session, crew, stop string)       { a[session+"/"+crew] = stop }

func TestATerminalPromptNeverAnnouncedAlertsOnceAfterARestart(t *testing.T) {
	ship := needsYou("Dory", "notification:permission_prompt")
	ship.Terminal, ship.StopID = &ships.TerminalWait{Permission: true}, "stop-1"
	crewed := needsYou("Nemo", ships.ReasonCrew)
	crewed.Crew = []ships.CrewBoat{{Name: "mate", Status: "needs_you", Reason: "question", Terminal: &ships.TerminalWait{}, StopID: "stop-2"}}
	list := []ships.Ship{ship, crewed}
	store := announcements{}
	start := func(notify bool) *push.Recorder {
		rec := &push.Recorder{}
		w := push.NewWatcher(func() bool { return false }, func(string) bool { return notify }, rec).WithAnnouncements(store)
		w.Ships(list)
		w.Ships(list)
		return rec
	}

	if got := start(true).Events(); len(got) != 2 {
		t.Fatalf("first start made %d events, want one for the ship and one for the boat: %+v", len(got), got)
	}
	if got := start(true).Events(); len(got) != 0 {
		t.Errorf("a restart repeated %+v", got)
	}

	ship.StopID = "stop-3"
	list = []ships.Ship{ship}
	if got := start(false).Events(); len(got) != 0 {
		t.Errorf("a muted fleet alerted: %+v", got)
	}
	if got := start(true).Events(); len(got) != 0 {
		t.Errorf("a prompt muted when it was first seen alerted later: %+v", got)
	}
}

func TestAnUncertainTerminalWaitAlertsAsOnlyPossible(t *testing.T) {
	ship := needsYou("Dory", "notification:terminal_wait")
	ship.Terminal, ship.StopID = &ships.TerminalWait{Uncertain: true}, "stop-1"
	r := newRig(t).started([]ships.Ship{working("Dory")}, nil)

	r.w.Ships([]ships.Ship{ship})

	if got := r.rec.Events(); len(got) != 1 || got[0].Event.Text != "may be waiting in its terminal" {
		t.Errorf("events = %+v, want one that says it may be waiting", got)
	}
}
