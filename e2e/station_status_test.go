package e2e

// Real Admirals on the fake tailnet: renaming a station from another one, and reading its status.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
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

	var mine struct {
		Self struct {
			ID, Name string
			Fleets   []fleet
		}
	}
	if _, list := a.call(t, http.MethodGet, "/api/stations"); json.Unmarshal(list, &mine) != nil || len(mine.Self.Fleets) == 0 {
		t.Fatalf("a's own fleets: %s", list)
	}
	aFleet := mine.Self.Fleets[0].Key
	link := fmt.Sprintf(`{"fleets":[{"station":%q,"fleet":%q},{"station":%q,"fleet":"w"}]}`, mine.Self.ID, aFleet, bID)
	if status, body := through(t, http.MethodPost, a.base()+"/api/v1/stations/links", "", link, nil); status/100 != 2 {
		t.Fatalf("linking from a: %d %s", status, body)
	}
	type ref struct{ Station, Fleet string }
	want := []ref{{mine.Self.ID, aFleet}, {bID, "w"}}
	eventually(t, "b listing the link made on a", func() (bool, string) {
		res := b.admiralCLI(t, "stations", "--json")
		var l struct{ Links []struct{ Fleets []ref } }
		ok := res.code == 0 && json.Unmarshal([]byte(res.stdout), &l) == nil && len(l.Links) == 1 &&
			len(l.Links[0].Fleets) == 2 && slices.Contains(l.Links[0].Fleets, want[0]) && slices.Contains(l.Links[0].Fleets, want[1])
		return ok, res.stdout + res.stderr
	})
	res := b.admiralCLI(t, "stations")
	if res.code != 0 || !strings.Contains(res.stdout, mine.Self.Name+"/"+aFleet) || !strings.Contains(res.stdout, "Studio/w") {
		t.Errorf("admiral stations on b does not show the link: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
}
