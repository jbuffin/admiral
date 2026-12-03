package e2e

// Real Admirals on the fake tailnet: pairing a station with one member of a group joins it to every member.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type stationsListing struct {
	Self     struct{ ID, Name string }
	Stations []struct{ ID, Name string }
}

func listStations(t *testing.T, s *station) stationsListing {
	t.Helper()
	res := s.admiralCLI(t, "stations", "--json")
	var l stationsListing
	if res.code != 0 || json.Unmarshal([]byte(res.stdout), &l) != nil || l.Self.ID == "" {
		t.Fatalf("admiral stations --json on %s: exit %d %q %q", s.node.dns, res.code, res.stdout, res.stderr)
	}
	return l
}

// ids is every station l names, itself included.
func (l stationsListing) ids() []string {
	out := []string{l.Self.ID}
	for _, s := range l.Stations {
		out = append(out, s.ID)
	}
	slices.Sort(out)
	return out
}

// addByCode runs `admiral stations add` on from with the code to shows.
func addByCode(t *testing.T, from, to *station) cliResult {
	t.Helper()
	until(t, "the station reporting its tailnet URL", func() bool {
		return to.remote(t, "/api/remote").URL == "https://"+to.node.dns+"/"
	})
	res := to.admiralCLI(t, "pair", "--json")
	var minted struct{ Code string }
	if res.code != 0 || json.Unmarshal([]byte(res.stdout), &minted) != nil || minted.Code == "" {
		t.Fatalf("admiral pair: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	name, _, _ := strings.Cut(to.node.dns, ".")
	return runAdmiralCLIInput(t, from.Home, from.Port, minted.Code+"\n", "stations", "add", name)
}

// stationCall makes one request from station i to station j with the token i holds for j, and says how it went.
func (m mesh) stationCall(t *testing.T, i, j int) (bool, string) {
	t.Helper()
	to := listStations(t, m.stations[j]).Self.ID
	raw, err := os.ReadFile(filepath.Join(m.stations[i].Home, "stations.json"))
	var held struct {
		Stations []struct{ ID, PeerToken string }
	}
	if err != nil || json.Unmarshal(raw, &held) != nil {
		return false, fmt.Sprintf("station store: %v", err)
	}
	for _, s := range held.Stations {
		if s.ID != to || s.PeerToken == "" {
			continue
		}
		status, body := through(t, http.MethodGet, m.fronts[i][j]+"/api/v1/remote", s.PeerToken, "", nil)
		return status == http.StatusOK, fmt.Sprintf("%d %s", status, body)
	}
	return false, "no token held"
}

func (m mesh) wantCalls(t *testing.T, i, j int) {
	t.Helper()
	eventually(t, fmt.Sprintf("a station-authenticated call from %s to %s", m.stations[i].node.dns, m.stations[j].node.dns), func() (bool, string) {
		return m.stationCall(t, i, j)
	})
}

func TestStationJoinsTheWholeGroupThroughOneMember(t *testing.T) {
	t.Parallel()
	m := startMesh(t, stationSpec{}, stationSpec{}, stationSpec{})
	a, b, c := m.stations[0], m.stations[1], m.stations[2]
	if res := addByCode(t, a, b); res.code != 0 {
		t.Fatalf("adding b from a: exit %d %q", res.code, res.stderr)
	}
	m.wantCalls(t, 0, 1)
	m.wantCalls(t, 1, 0)

	if res := addByCode(t, b, c); res.code != 0 {
		t.Fatalf("adding c from b: exit %d %q", res.code, res.stderr)
	}
	want := []string{listStations(t, a).Self.ID, listStations(t, b).Self.ID, listStations(t, c).Self.ID}
	slices.Sort(want)
	for _, s := range []*station{a, b, c} {
		eventually(t, s.node.dns+" listing the whole group", func() (bool, string) {
			got := listStations(t, s).ids()
			return slices.Equal(got, want), fmt.Sprint(got)
		})
	}
	for i := range m.stations {
		for j := range m.stations {
			if i != j {
				m.wantCalls(t, i, j)
			}
		}
	}
}

func TestStationInAnotherGroupIsRefused(t *testing.T) {
	t.Parallel()
	const outsider = "0123456789abcdef0123456789abcdef"
	seeded := func(t *testing.T, home string) {
		t.Helper()
		record := `{"stations":[{"id":"` + outsider + `","name":"Outsider","login":"` + tsLogin + `","nodeId":"n-outsider",` +
			`"nodeName":"outsider.tailnet-fake.ts.net","tokenHash":"fake-token-hash-outsider","peerToken":"fake-token-outsider"}]}`
		if err := os.WriteFile(filepath.Join(home, "stations.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := startMesh(t, stationSpec{}, stationSpec{}, stationSpec{seed: seeded})
	a, b, d := m.stations[0], m.stations[1], m.stations[2]
	if res := addByCode(t, a, b); res.code != 0 {
		t.Fatalf("adding b from a: exit %d %q", res.code, res.stderr)
	}
	m.wantCalls(t, 0, 1)
	until(t, "the third station listing its outsider", func() bool {
		return slices.Contains(listStations(t, d).ids(), outsider)
	})

	res := addByCode(t, a, d)
	if said := strings.ToLower(res.stderr); res.code != 1 || !strings.Contains(said, "another group") || !strings.Contains(said, "leave") {
		t.Errorf("adding a station from another group: exit %d %q %q, want 1 saying it must leave that group first", res.code, res.stdout, res.stderr)
	}
	if got := listStations(t, a).Stations; len(got) != 1 {
		t.Errorf("a lists %+v after the refusal, want only b", got)
	}
}
