package e2e

// Real Admirals on the fake tailnet: renaming a station from another one, and reading its status.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/moor"
)

func TestStationRenamedFromAnotherShowsItsNameAndStatus(t *testing.T) {
	t.Parallel()
	moored := func(t *testing.T, home string) {
		t.Helper()
		if err := moor.Write(home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "w"}); err != nil {
			t.Fatal(err)
		}
	}
	m := startMesh(t, stationSpec{}, stationSpec{seed: moored})
	a, b := m.stations[0], m.stations[1]
	if res := addByCode(t, a, b); res.code != 0 {
		t.Fatalf("adding b from a: exit %d %q", res.code, res.stderr)
	}
	m.wantCalls(t, 0, 1)
	m.wantCalls(t, 1, 0)
	bID := listStations(t, b).Self.ID

	status, body := through(t, http.MethodPatch, a.base()+"/api/v1/stations/"+bID, "", `{"name":"Studio"}`, nil)
	if status != http.StatusOK {
		t.Fatalf("renaming b from a: %d %s", status, body)
	}
	eventually(t, "b calling itself Studio", func() (bool, string) {
		_, version := through(t, http.MethodGet, b.base()+"/api/version", "", "", nil)
		_, list := b.call(t, http.MethodGet, "/api/stations")
		var v versionView
		var l stationsListing
		ok := json.Unmarshal(version, &v) == nil && json.Unmarshal(list, &l) == nil &&
			v.Station.Name == "Studio" && l.Self.Name == "Studio"
		return ok, fmt.Sprintf("%s / %s", version, list)
	})

	var own struct{ Version string }
	if _, version := through(t, http.MethodGet, b.base()+"/api/version", "", "", nil); json.Unmarshal(version, &own) != nil || own.Version == "" {
		t.Fatalf("b's own version: %s", version)
	}
	type fleet struct{ Key, Name string }
	eventually(t, "a listing b online with its version, ship and fleet", func() (bool, string) {
		code, list := a.call(t, http.MethodGet, "/api/stations")
		var l struct {
			Stations []struct {
				ID, Name, Version string
				Online            bool
				Ships             int
				Fleets            []fleet
			}
		}
		if code != http.StatusOK || json.Unmarshal(list, &l) != nil || len(l.Stations) != 1 {
			return false, string(list)
		}
		s := l.Stations[0]
		return s.ID == bID && s.Name == "Studio" && s.Online && s.Version == own.Version && s.Ships == 1 &&
			slices.Equal(s.Fleets, []fleet{{"w", "W"}}), string(list)
	})
}
