package ships

// A ship launched on this station from a paired station's fleet records that station and fleet, from the caller's token alone.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
)

func crossedBody(checkout string) string {
	return `{"fleet":"work","launching_fleet":"alpha","harness":"claude","model":"opus","skill":{"kind":"none"},"dir":"` + checkout + `","name":"Saltpaw","session":"saltpaw"}`
}

// onlyShip is the one ship the service lists or is starting.
func onlyShip(t *testing.T, s *Service) map[string]any {
	t.Helper()
	all := append(s.List(), s.Pending()...)
	if len(all) != 1 {
		t.Fatalf("ships = %d, want 1", len(all))
	}
	return shipJSON(t, all[0])
}

func TestAStationsLaunchRecordsTheCallerAndItsFleetOnTheShip(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	if rec := stationPost(r.s, thereID, crossedBody(r.checkout)); rec.Code != http.StatusCreated {
		t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	r.started(t, 1)
	got := onlyShip(t, r.s)
	for field, want := range map[string]string{"launching_station": thereID, "launching_fleet": "alpha", "fleet": "work"} {
		if got[field] != want {
			t.Errorf("the ship's %s = %v, want %q", field, got[field], want)
		}
	}
	if _, has := got["order_station"]; has {
		t.Errorf("the ship's order_station = %v, want none: a crossing is not a sent order", got["order_station"])
	}
	var lines []map[string]any
	waitUntil(t, "the launched record", func() bool {
		lines = outcomeLines(t, r.home, got["session"].(string), "launched")
		return len(lines) == 1
	})
	if lines[0]["launching_station"] != thereID || lines[0]["launching_fleet"] != "alpha" {
		t.Errorf("the launched record = %v, want launching_station %q and launching_fleet alpha", lines[0], thereID)
	}
}

func TestOnlyAStationCallersWordCountsForTheLaunchingFleetAndStation(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ station, path string }{
		"a browser":                    {"", "/api/v1/ships"},
		"a station's own fleet launch": {thereID, "/api/v1/ships?fleet_launch=1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _ := relayedRig(t)
			body := strings.Replace(crossedBody(r.checkout), `"launching_fleet"`, `"launching_station":"forged-station","launching_fleet"`, 1)
			req := httptest.NewRequest("POST", tc.path, strings.NewReader(body))
			req.Header.Set("X-Test-Station", tc.station)
			rec := httptest.NewRecorder()
			r.s.serveLaunch(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("launch = %d %s, want 201", rec.Code, rec.Body)
			}
			r.started(t, 1)
			// A crossing from the same station, so a ship with nothing recorded can't pass for one that recorded right.
			if rec := stationPost(r.s, thereID, crossedBody(r.checkout)); rec.Code != http.StatusCreated {
				t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
			}
			var recorded []string
			for _, sh := range append(r.s.List(), r.s.Pending()...) {
				if j := shipJSON(t, sh); j["launching_station"] != nil || j["launching_fleet"] != nil {
					recorded = append(recorded, sh.Session)
				}
			}
			if len(recorded) != 1 {
				t.Errorf("ships with a launching fleet or station = %v, want only the crossing", recorded)
			}
		})
	}
}

func TestAStationsLaunchThatNamesNoFleetLeavesAPlainShip(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	body := strings.Replace(crossedBody(r.checkout), `"launching_fleet":"alpha",`, "", 1)
	if rec := stationPost(r.s, thereID, body); rec.Code != http.StatusCreated {
		t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	got := onlyShip(t, r.s)
	if got["launching_station"] != nil || got["launching_fleet"] != nil {
		t.Errorf("launching = %v / %v, want neither recorded without a fleet", got["launching_station"], got["launching_fleet"])
	}
}

func TestAStationSpoofingTheLaunchingStationKeepsItsOwnID(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	body := strings.Replace(crossedBody(r.checkout), `"launching_fleet"`, `"launching_station":"forged-station","launching_fleet"`, 1)
	if rec := stationPost(r.s, thereID, body); rec.Code != http.StatusCreated {
		t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	r.started(t, 1)
	if got := onlyShip(t, r.s)["launching_station"]; got != thereID {
		t.Errorf("the ship's launching_station = %v, want the caller %q", got, thereID)
	}
}

func TestACrossedShipKeepsItsLaunchingFleetThroughAMooringAndAWake(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.mustLaunch(t, func(q *launcher.Request) {
		q.Name, q.Session, q.LaunchingStation, q.LaunchingFleet = "Saltpaw", "saltpaw", thereID, "alpha"
	})
	r.exitAndMoor(t)
	r.kill(t, "saltpaw")
	woken, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	got := shipJSON(t, woken)
	if got["launching_station"] != thereID || got["launching_fleet"] != "alpha" {
		t.Errorf("woken ship = launching %v / %v, want %q / alpha", got["launching_station"], got["launching_fleet"], thereID)
	}
}

func TestTheRunningStationsFleetStillSeesACrossedShipInItsList(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	if rec := stationPost(r.s, thereID, crossedBody(r.checkout)); rec.Code != http.StatusCreated {
		t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	r.started(t, 1)
	req := httptest.NewRequest("GET", "/api/v1/ships", nil).WithContext(actor.WithFleet(context.Background(), "work"))
	rec := httptest.NewRecorder()
	r.s.serveList(rec, req)
	var got struct {
		Ships []map[string]any `json:"ships"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Ships) != 1 {
		t.Fatalf("AdmiralBot's list = %s, want the one crossed ship", rec.Body)
	}
	if got.Ships[0]["launching_fleet"] != "alpha" {
		t.Errorf("listed ship's launching_fleet = %v, want alpha, so the bot can tell whose it is", got.Ships[0]["launching_fleet"])
	}
}

func relayedShip(session, launchingStation, launchingFleet string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"station": thereID, "session": session, "name": session, "fleet": "work",
		"launching_station": launchingStation, "launching_fleet": launchingFleet})
	return raw
}

func TestAFleetsAdmiralBotListsTheCrossedShipsItLaunchedOnAnotherStationAndNoOtherFleetsDo(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	r.s.StationID = hereID
	r.s.StationShips = func() []json.RawMessage {
		return []json.RawMessage{
			relayedShip("crossed", hereID, "alpha"),
			relayedShip("theirs", thereID, "alpha"),
			relayedShip("another-fleets", hereID, "beta"),
			relayedShip("plain", "", ""),
		}
	}
	list := func(fleet string) []string {
		req := httptest.NewRequest("GET", "/api/v1/ships", nil).WithContext(actor.WithFleet(context.Background(), fleet))
		rec := httptest.NewRecorder()
		r.s.serveList(rec, req)
		var got struct {
			Ships []struct{ Session, Station string } `json:"ships"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("list = %s", rec.Body)
		}
		var out []string
		for _, sh := range got.Ships {
			out = append(out, sh.Session+"@"+sh.Station)
		}
		return out
	}
	if got := list("alpha"); !slices.Equal(got, []string{"crossed@" + thereID}) {
		t.Errorf("fleet alpha's AdmiralBot lists %v, want only its crossed ship, marked with the station it runs on", got)
	}
	if got := list("beta"); !slices.Equal(got, []string{"another-fleets@" + thereID}) {
		t.Errorf("fleet beta's AdmiralBot lists %v, want only its own crossed ship", got)
	}
	// A local fleet sharing the running station's fleet key is not the launching fleet.
	if got := list("work"); len(got) != 0 {
		t.Errorf("fleet work's AdmiralBot lists %v, want none: key alone doesn't match across stations", got)
	}
}

func TestAnOlderStationsCrewBoatReadsUnknownAccess(t *testing.T) {
	got := Decode([]json.RawMessage{json.RawMessage(`{"crew":[{"name":"mate"}]}`)})

	out, err := json.Marshal(got[0].Crew[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"access":"unknown"`, `"launch_args":[]`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("boat = %s, want %s", out, want)
		}
	}
}

func TestAPeersRawLaunchArgsComeOutRedacted(t *testing.T) {
	got := Decode([]json.RawMessage{json.RawMessage(`{"crew":[{"name":"a","harness":"claude","launch_args":["--model","opus","--mcp-config","fake-token-work-2"]},{"name":"b","launch_args":["--model","fake-token-work-2"]}]}`)})

	if want := []string{"--model", "opus", "--mcp-config", "\u2026"}; !slices.Equal(got[0].Crew[0].LaunchArgs, want) {
		t.Errorf("launch args = %q, want %q", got[0].Crew[0].LaunchArgs, want)
	}
	if want := []string{"--model", "\u2026"}; !slices.Equal(got[0].Crew[1].LaunchArgs, want) {
		t.Errorf("an unnamed harness's launch args = %q, want %q", got[0].Crew[1].LaunchArgs, want)
	}
}

// A forwarded launch's issues are held here like a local one's, and only the engineer's anyway gets past.
func TestAStationsLaunchOnIssuesHoldsThemHere(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	body := func(extra string) string {
		return `{"fleet":"work","harness":"claude","model":"opus","skill":{"kind":"none"},"dir":"` + r.checkout + `","issues":["` + keyIssueA + `"]` + extra + `}`
	}
	first := stationPost(r.s, thereID, body(""))
	if first.Code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", first.Code, first.Body)
	}
	if got := onlyShip(t, r.s)["url"]; got != keyIssueA {
		t.Errorf("url = %v, want %s", got, keyIssueA)
	}
	wantRefusalBody(t, stationPost(r.s, thereID, body("")), map[string]string{"cause": "issue_held", "held_station": "", "held_station_id": ""})
	if rec := stationPost(r.s, thereID, body(`,"anyway":true`)); rec.Code != http.StatusCreated {
		t.Errorf("launch anyway = %d %s, want 201", rec.Code, rec.Body)
	}
}

func TestAStartingShipNamesWhoLaunchedIt(t *testing.T) {
	t.Parallel()
	for name, req := range map[string]launcher.Request{
		"sent by a station":          {LaunchingStation: thereID, LaunchingFleet: "alpha", SentByStation: thereID},
		"an older crossed ship":      {LaunchingStation: thereID, LaunchingFleet: "alpha"},
		"sent with no launching end": {SentByStation: thereID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &Service{Host: newTestHost("tmux", t.TempDir()+"/tmux.sock")}
			key := OrderKey{OrderID: "ship-1"}
			s.holdUnlisted(key, "ship-1", "", nil)
			s.setUnlistedLaunching(key, req)
			got := s.Pending()
			if len(got) != 1 || got[0].LaunchingStation != req.LaunchingStation || got[0].LaunchingFleet != req.LaunchingFleet || got[0].SentByStation != req.SentByStation {
				t.Errorf("Pending = %+v, want the ship naming %+v", got, req)
			}
		})
	}
}
