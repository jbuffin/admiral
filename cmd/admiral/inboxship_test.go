package main

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

func TestAnInboxItemNamesALostShipFromItsLaunchRecordBeforeAKeptOne(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", Color: "#123456"}}}
	svc := &ships.Service{State: st, Host: fakehost.New(),
		Launcher: &launcher.Launcher{Home: home, Config: func() *config.Config { return cfg }}}
	if err := st.KeepInbox("saltpaw", state.KeptShip{Name: "Old Saltpaw", Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if err := moor.WriteLaunch(home, moor.LaunchRecord{Record: moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Title: "Read the logs"}, LostAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	got, ok := inboxShip(svc, st)("saltpaw")
	want := inbox.ShipInfo{Name: "Saltpaw", Title: "Read the logs", Harness: "claude", Fleet: "work", FleetName: "Work", FleetColor: "#123456"}
	if !ok || got != want {
		t.Errorf("inbox ship of a lost ship = %+v, %v, want %+v", got, ok, want)
	}
}
