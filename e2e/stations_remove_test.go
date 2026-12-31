package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestRemovingAStationLeavesItsShipRunningInItsDockedFleetAlone(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	if err := os.WriteFile(wb.cue, []byte("hook working\nwait go\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wb.cloneRoot = wb.mkdir(filepath.Join(wb.work, "clones"))
	wb.newFakeGH()
	path := fakeStationPath(t)
	a, b := startStations(t, stationSpec{world: wa}, stationSpec{world: wb,
		seed: func(_ *testing.T, home string) {
			wb.home = home
			wb.proveGuard("w")
		},
		env: func(*station, tailnetNode) []string { return []string{path} }})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	wa.home, wb.home = a.Home, b.Home
	idA, idB := pairStations(t, a, b)
	nameB := stationName(t, b)
	eventually(t, "station A being able to ask station B", func() (bool, string) {
		code, body := send(t, http.MethodGet, a.base()+"/api/v1/stations/"+idB+"/launch-orders/station", nil)
		return code == http.StatusOK, body
	})
	code, body := send(t, http.MethodPost, a.base()+"/api/v1/stations/"+idB+"/ships",
		map[string]any{"fleet": "w", "harness": "claude", "skill": noSkill, "dir": wb.checkout("proj"), "station_fleet": "w", "link": true})
	if code != http.StatusCreated {
		t.Fatalf("launch on station B through A = %d, want 201: %s", code, body)
	}
	session := decodeShip(t, body).Session
	wb.record(session)
	// launched reports the ship's fleet on B and the station it was launched from.
	launched := func() (fleet, from, raw string) {
		_, raw = send(t, http.MethodGet, wb.in.LocalURL+"/api/ships", nil)
		var got struct {
			Ships []struct {
				Session, Fleet   string
				LaunchingStation string `json:"launching_station"`
			}
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("ships on B: %v: %s", err, raw)
		}
		for _, sh := range got.Ships {
			if sh.Session == session {
				return sh.Fleet, sh.LaunchingStation, raw
			}
		}
		return "", "", raw
	}
	if fleet, from, raw := launched(); fleet != "w" || from != idA {
		t.Fatalf("the ship is in fleet %q, launched from %q, want w and A: %s", fleet, from, raw)
	}

	if res := a.admiralCLI(t, "stations", "remove", "--yes", nameB); res.code != 0 {
		t.Fatalf("admiral stations remove: exit %d %q %q", res.code, res.stdout, res.stderr)
	}

	eventually(t, "station B learning it was removed and keeping the ship as its own", func() (bool, string) {
		fleet, from, raw := launched()
		_, stations := send(t, http.MethodGet, b.base()+"/api/v1/stations", nil)
		var group struct {
			Self struct {
				Removed *struct{ By string } `json:"removed"`
			} `json:"self"`
			Stations []any `json:"stations"`
		}
		ok := json.Unmarshal([]byte(stations), &group) == nil && group.Self.Removed != nil && group.Self.Removed.By != "" && len(group.Stations) == 0
		return ok && fleet == "w" && from == "", raw + " " + stations
	})
	wb.mustTmux("has-session", "-t", "="+session)
	_, after := send(t, http.MethodGet, a.base()+"/api/v1/stations", nil)
	var group struct{ Stations []any }
	if err := json.Unmarshal([]byte(after), &group); err != nil || len(group.Stations) != 0 {
		t.Errorf("station A still lists %s", after)
	}
}
