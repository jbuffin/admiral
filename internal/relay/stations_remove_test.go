// What the relay does about a station that ended the pairing, and what it says a removal would take away.
package relay_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

type refusal struct{ station, token, body string }

func TestARefusalThatEndsThePairingIsReported(t *testing.T) {
	const gone = `{"code":"station_removed","by":"Mac Studio","at":"2026-12-03T09:00:00Z","joined":1}`
	var mu sync.Mutex
	var reported []refusal
	rig := newOfflineRig(t, func(m *mac) { m.status = http.StatusUnauthorized }, func(r *relay.Relay) {
		r.Refused = func(station, token string, body []byte) {
			mu.Lock()
			defer mu.Unlock()
			reported = append(reported, refusal{station, token, string(body)})
		}
	})
	all := func() []refusal {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(reported)
	}
	at := time.Minute
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		rig.mac.set(func(m *mac) { m.status = status })
		rig.at(at)
		at += time.Minute
	}
	if got := all(); len(got) != 0 {
		t.Fatalf("a refusal that leaves the pairing alone was reported: %+v", got)
	}

	rig.mac.set(func(m *mac) { m.status, m.body = http.StatusGone, gone })
	rig.at(at)

	got := all()
	if len(got) == 0 || got[0] != (refusal{aID, "fake-token-call-a", gone}) {
		t.Errorf("reported refusals = %+v, want the 410 of %s with the token held and its body", got, aID)
	}
}

// fleetFrame is the ships of station: underway ones, then moored ones.
func fleetFrame(station string, underway, moored int) string {
	list := []map[string]any{}
	for i := range underway + moored {
		status := "underway"
		if i >= underway {
			status = "moored"
		}
		list = append(list, map[string]any{"station": station, "session": "ship-" + string(rune('a'+i)), "status": status})
	}
	b, _ := json.Marshal(map[string]any{"type": "ships", "ships": list})
	return string(b)
}

type removalCount struct {
	Name           string `json:"name"`
	Ships          int    `json:"ships"`
	Moored         int    `json:"moored"`
	KeepsRunningOn string `json:"keeps_running_on"`
	Known          string `json:"known"`
}

func askRemoval(t *testing.T, r *relay.Relay, id string) (int, removalCount, string) {
	t.Helper()
	mux := http.NewServeMux()
	r.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stations/"+id+"/removal", nil))
	var got removalCount
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("removal of %s: %v: %s", id, err, rec.Body)
		}
	}
	return rec.Code, got, rec.Body.String()
}

func wantRemoval(t *testing.T, r *relay.Relay, id string, want removalCount) {
	t.Helper()
	code, got, body := askRemoval(t, r, id)
	if code != http.StatusOK || got != want {
		t.Errorf("GET removal of %s: %d %s, want %+v", id, code, body, want)
	}
}

func TestARemovalCountsTheShipsListedForAStationLiveThenLastKnown(t *testing.T) {
	rig := newOfflineRig(t, func(m *mac) { m.greet = []string{fleetFrame(aID, 2, 1)} })
	rig.waitHeld(aID+"/ship-a", aID+"/ship-b", aID+"/ship-c")

	wantRemoval(t, rig.r, aID, removalCount{Name: "Mac Studio", Ships: 3, Moored: 1, KeepsRunningOn: "Mac Studio", Known: "live"})
	rig.mac.goDark()
	rig.at(5 * time.Minute)
	wantRemoval(t, rig.r, aID, removalCount{Name: "Mac Studio", Ships: 3, Moored: 1, KeepsRunningOn: "Mac Studio", Known: "last_known"})
}

func TestARemovalOfAStationNeverHeardFromGivesNoCount(t *testing.T) {
	rig := newOfflineRig(t, func(m *mac) { m.refuse, m.silent = true, true })
	rig.at(time.Minute)

	wantRemoval(t, rig.r, aID, removalCount{Name: "Mac Studio", KeepsRunningOn: "Mac Studio", Known: "none"})
}

func TestLeavingCountsTheShipsOfEveryOtherStation(t *testing.T) {
	rig := newOfflineRig(t, func(m *mac) { m.greet = []string{fleetFrame(aID, 2, 1)} })
	other := newMac(t, fleetFrame(bID, 1, 1))
	rig.stations.set(auth.PairedStation{ID: aID, Name: "Mac Studio", URL: rig.mac.url, Token: "fake-token-call-a"},
		auth.PairedStation{ID: bID, Name: "Mac mini", URL: other.url, Token: "fake-token-call-b"})
	rig.eventually("the ships of both", func() bool { return len(rig.r.Ships()) == 5 })

	_, got, body := askRemoval(t, rig.r, selfID)

	if got.Ships != 5 || got.Moored != 2 || got.KeepsRunningOn != "" {
		t.Errorf("GET removal of this station: %s, want 5 ships, 2 moored and nothing named to keep them", body)
	}
}

func TestARemovalCountIsForPeopleAboutAPairedStation(t *testing.T) {
	rig := newOfflineRig(t, nil)

	if code, _, body := askRemoval(t, rig.r, bID); code != http.StatusNotFound || !strings.Contains(body, "no such station") {
		t.Errorf("removal of a station that is not paired: %d %s, want 404 no such station", code, body)
	}
	rig.r.StationOf = func(*http.Request) string { return aID }
	if code, _, body := askRemoval(t, rig.r, aID); code != http.StatusForbidden {
		t.Errorf("a station asks what a removal would take: %d %s, want 403", code, body)
	}
}
