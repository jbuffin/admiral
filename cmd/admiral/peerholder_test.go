package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestARoutinesPeerHolderIsAnotherStationsShipOnAnIssueOnly(t *testing.T) {
	const issue, pr = "https://github.com/acme/api/issues/7", "https://github.com/acme/api/pull/8"
	peer, err := json.Marshal(map[string]any{"session": "dory", "url": issue, "prs": []map[string]any{{"url": pr}},
		"status": ships.StatusUnderway, "station": "there"})
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	svc := &ships.Service{
		// never run, and an empty home, so this station lists no ships
		Host:           sessionhost.New("tmux", filepath.Join(home, "tmux.sock")),
		Launcher:       &launcher.Launcher{Home: home, Config: func() *config.Config { return &config.Config{} }},
		StationShips:   func() []json.RawMessage { return []json.RawMessage{peer} },
		PairedStations: func() map[string]string { return map[string]string{"there": "Studio Mac"} },
	}
	holder := peerHolder(svc.GroupClaims)
	if session, station, held := holder("work", issue); !held || session != "dory" || station != "Studio Mac" {
		t.Errorf("issue = %q, %q, %v; want dory on Studio Mac", session, station, held)
	}
	if session, station, held := holder("work", pr); held {
		t.Errorf("pull request = %q, %q, held; want PRs left to this station", session, station)
	}

	own := peerHolder(func() map[string]ships.Holder {
		key, _ := ships.ClaimKey(issue)
		return map[string]ships.Holder{key: {Ship: ships.Ship{Session: "marlin"}}}
	})
	if session, _, held := own("work", issue); held {
		t.Errorf("this station's own holder %q read as a peer's", session)
	}
}
