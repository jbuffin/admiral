package follow

// A child another station's ship claims counts as claimed, and says who holds it.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ships"
)

func (r *rig) peerClaims(num int) {
	key, ok := ships.ClaimKey(issURL(num))
	if !ok {
		r.t.Fatalf("no claim key for %s", issURL(num))
	}
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{key: {Ship: ships.Ship{Name: "Dory", Session: "dory", Fleet: "work", FleetName: "Work"},
			Station: "Studio Mac", StationID: "22222222222222222222222222222222"}}
	}
}

func TestAChildAnotherStationsShipClaimsIsUnderwayNamingItsStationAndIsNotNextToLaunch(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.peerClaims(21)
	code, body := r.do("GET", "/api/campaigns/"+c.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("GET campaign = %d %s", code, body)
	}
	var got struct{ Root peerNode }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	n := got.Root.child(issURL(21))
	if n == nil || n.Status != "underway" || n.Ship != "Dory" || n.ShipStation != "Studio Mac" || n.ShipStationID != "22222222222222222222222222222222" {
		t.Errorf("child 21 = %+v, want underway, ship Dory, ship_station Studio Mac and its ship_station_id", n)
	}
	// A commitment's pass launches only what the snapshot has an order for.
	if o, ok := r.svc.Snapshot(c.ID).Orders[issURL(21)]; ok {
		t.Errorf("snapshot still offers child 21 to launch: %+v", o)
	}
}

func TestAChildWhoseShipIsLostStaysUnderwayAndSaysSo(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	own, _ := ships.ClaimKey(issURL(31))
	peer, _ := ships.ClaimKey(issURL(41))
	r.svc.Claims = func() map[string]string { return map[string]string{own: "Marlin"} }
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{
			own:  {Ship: ships.Ship{Name: "Marlin", Status: ships.StatusLost}},
			peer: {Ship: ships.Ship{Name: "Dory", Status: ships.StatusLost}, Station: "Studio Mac", StationID: "22222222222222222222222222222222"},
		}
	}
	code, body := r.do("GET", "/api/campaigns/"+c.ID, nil)
	var got struct{ Root peerNode }
	if err := json.Unmarshal(body, &got); err != nil || code != http.StatusOK {
		t.Fatalf("GET campaign = %d %s: %v", code, body, err)
	}
	for _, url := range []string{issURL(31), issURL(41)} {
		if n := got.Root.child(url); n == nil || n.Status != "underway" || !n.ShipLost {
			t.Errorf("%s = %+v, want underway with ship_lost", url, n)
		}
	}
	// A ship of this station carries no station, so the peer's is the only one.
	if n := got.Root.child(issURL(41)); n == nil || n.ShipStationID != "22222222222222222222222222222222" || strings.Count(string(body), `"ship_station_id"`) != 1 {
		t.Errorf("want ship_station_id on the peer's child alone: %s", body)
	}
}

func TestAdmiralBotReadsAnotherStationsHolderAsAShipInItsFleetOnItsStation(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	named, _ := ships.ClaimKey(issURL(31))
	unnamed, _ := ships.ClaimKey(issURL(41))
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{
			named:   {Ship: ships.Ship{Name: "Dory", Session: "dory", Fleet: "work", FleetName: "Work"}, Station: "Studio Mac", StationID: "22222222222222222222222222222222"},
			unnamed: {Ship: ships.Ship{Session: "vesper-vane", Fleet: "side"}, Station: "Studio Mac", StationID: "22222222222222222222222222222222"},
		}
	}
	// A person's read names the station by ID, which AdmiralBot's does not get.
	if code, body := r.do("GET", "/api/campaigns/"+c.ID, nil); code != http.StatusOK || !strings.Contains(string(body), `"ship_station_id":"22222222222222222222222222222222"`) {
		t.Errorf("GET campaign = %d %s, want ship_station_id", code, body)
	}
	req := httptest.NewRequest("GET", "/api/campaigns/"+c.ID, nil)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req.WithContext(actor.WithFleet(context.Background(), c.Fleet)))
	var got struct{ Root peerNode }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET campaign = %d %s: %v", rec.Code, rec.Body, err)
	}
	for url, want := range map[string]string{issURL(31): "a ship in fleet Work on Studio Mac", issURL(41): "a ship in fleet side on Studio Mac"} {
		if n := got.Root.child(url); n == nil || n.Ship != want || n.ShipStation != "Studio Mac" {
			t.Errorf("%s = %+v, want ship %q on Studio Mac", url, n, want)
		}
	}
	for _, private := range []string{"Dory", "dory", "vesper-vane", "ship_station_id", "22222222222222222222222222222222"} {
		if strings.Contains(rec.Body.String(), private) {
			t.Errorf("body gives the peer's %q: %s", private, rec.Body)
		}
	}
}

type peerNode struct {
	URL           string      `json:"url"`
	Status        string      `json:"status"`
	Ship          string      `json:"ship"`
	ShipStation   string      `json:"ship_station"`
	ShipStationID string      `json:"ship_station_id"`
	ShipLost      bool        `json:"ship_lost"`
	Children      []*peerNode `json:"children"`
}

func (n *peerNode) child(url string) *peerNode {
	if n.URL == url {
		return n
	}
	for _, c := range n.Children {
		if f := c.child(url); f != nil {
			return f
		}
	}
	return nil
}

func TestAHandLaunchOfAChildAnotherStationClaimsIsRefusedUntilItSaysAnyway(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.peerClaims(21)
	req := map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/tmp/widgets"}
	code, body := r.launch(c.ID, req)
	var got map[string]string
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusConflict {
		t.Fatalf("launch = %d %s, want a 409 JSON body", code, body)
	}
	if got["cause"] != "issue_held" || got["held_by"] != "dory" || got["held_station"] != "Studio Mac" ||
		got["held_station_id"] != "22222222222222222222222222222222" || !strings.Contains(got["error"], "Studio Mac") {
		t.Errorf("body = %v, want cause issue_held, the holder's session, station and ID, and the station in the error", got)
	}
	if n := len(r.launches()); n != 0 {
		t.Fatalf("Launch called %d times without anyway", n)
	}
	req["anyway"] = true
	if code, body := r.launch(c.ID, req); code != http.StatusCreated {
		t.Fatalf("launch anyway = %d %s, want 201", code, body)
	}
	if l := r.launches(); len(l) != 1 || !l[0].Anyway {
		t.Errorf("Launch got %+v, want one request with Anyway", l)
	}

	// A child this station holds keeps a refusal with no station.
	key, _ := ships.ClaimKey(issURL(21))
	r.svc.GroupClaims = func() map[string]ships.Holder {
		return map[string]ships.Holder{key: {Ship: ships.Ship{Name: "Marlin", Session: "marlin"}}}
	}
	r.svc.Claims = func() map[string]string { return map[string]string{key: "Marlin"} }
	code, body = r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/tmp/widgets"})
	if code != http.StatusConflict || strings.Contains(body, "held_station") {
		t.Errorf("local-held launch = %d %s, want 409 with no held_station", code, body)
	}
}

func TestASliceNamingAChildAnotherStationClaimsStaysRefusedWithAnywayAndNamesTheHolder(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	r.peerClaims(31)
	r.svc.Launch = func(context.Context, launcher.Request) (ships.Ship, *launcher.Error) {
		t.Error("a slice past another station's claim reached Launch")
		return ships.Ship{}, nil
	}
	req := sliceBody(31, 32)
	req["anyway"] = true
	code, body := r.launch(c.ID, req)
	if code != http.StatusConflict || !strings.Contains(body, "Dory") || !strings.Contains(body, "Studio Mac") {
		t.Errorf("slice = %d %s, want 409 naming Dory on Studio Mac", code, body)
	}
}
