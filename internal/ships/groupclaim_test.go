package ships

// An issue claimed on any station of the group refuses a second launch.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/testexe"
)

// claimRig is a service whose host is known and lists no session, with no tmux; it can refuse launches, not start them.
func claimRig(t *testing.T) *mooredFixture {
	t.Helper()
	f := mooredService(t, nil)
	dir := t.TempDir()
	tmux := filepath.Join(dir, "tmux")
	// Answers every control-mode command with an empty reply.
	script := "#!/bin/sh\nwhile read -r line; do printf '%%begin 1 1 1\\n%%end 1 1 1\\n'; done\n"
	testexe.Write(t, tmux, script)
	f.s.Host = newTestHost(tmux, filepath.Join(dir, "tmux.sock"))
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { stop(); <-done })
	go func() { defer close(done); f.s.Host.Run(ctx) }()
	select {
	case <-f.s.Host.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	return f
}

// ownClaim leaves this station a moored ship Saltpaw holding url.
func ownClaim(t *testing.T, f *mooredFixture, url string) {
	t.Helper()
	err := moor.Write(f.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
		URL: url, MooredAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
}

// peerClaim has station Studio Mac list the ship Dory, in its fleet Work, holding url.
func peerClaim(s *Service, url string) {
	ship, _ := json.Marshal(map[string]any{"name": "Dory", "session": "dory", "fleet": "work", "fleet_name": "Work",
		"url": url, "status": StatusUnderway, "station": thereID})
	s.StationShips = func() []json.RawMessage { return []json.RawMessage{ship} }
	s.PairedStations = func() map[string]string { return map[string]string{thereID: "Studio Mac"} }
}

func handLaunchOf(t *testing.T, s *Service, url string) *httptest.ResponseRecorder {
	t.Helper()
	return launchPost(t, s, `{"fleet":"work","harness":"claude","issues":["`+url+`"]}`)
}

// wantRefusalBody asserts a 409 whose body holds each of want; a want of "" means the key is absent.
func wantRefusalBody(t *testing.T, rec *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	if rec.Code != http.StatusConflict {
		t.Fatalf("launch = %d %s, want 409", rec.Code, rec.Body)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %q, want %q (body %s)", key, got[key], value, rec.Body)
		}
	}
}

var heldByDory = map[string]string{"error": "this issue already has a ship (dory on Studio Mac)",
	"cause": "issue_held", "held_by": "dory", "held_station": "Studio Mac", "held_station_id": thereID}

func TestARefusalForThisStationsClaimNamesTheShipAndNoStation(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	ownClaim(t, f, keyIssueA)
	wantRefusalBody(t, handLaunchOf(t, f.s, keyIssueA), map[string]string{"error": "this issue already has a ship (Saltpaw)",
		"cause": "issue_held", "held_by": "saltpaw", "held_station": "", "held_station_id": ""})
}

func TestAHandLaunchOfAnIssueAnotherStationHoldsIsRefusedNamingShipAndStation(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerClaim(f.s, keyIssueA)
	wantRefusalBody(t, handLaunchOf(t, f.s, keyIssueA), heldByDory)
}

func TestAnotherStationsClaimHoldsAnySpellingOfTheIssue(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerClaim(f.s, "https://github.com/Acme/Widgets/issues/41")
	wantRefusalBody(t, handLaunchOf(t, f.s, keyIssueA+"#x"), heldByDory)
}

func TestNoUnattendedLaunchGetsPastAnotherStationsClaim(t *testing.T) {
	t.Parallel()
	issues := []string{keyIssueA}
	for name, c := range map[string]struct {
		actorFleet string
		req        launcher.Request
		holder     string
	}{
		"AdmiralBot": {"work", launcher.Request{Issues: issues, Anyway: true}, "a ship in fleet Work on Studio Mac"},
		"routine":    {"", launcher.Request{Issues: issues, RoutineKey: "routine:r1", Anyway: true}, "dory on Studio Mac"},
		"commitment": {"", launcher.Request{Issues: issues, CommitmentKey: "commitment:c1", ByFleet: "work", Anyway: true}, "a ship in fleet Work on Studio Mac"},
		"event":      {"", launcher.Request{EventURL: keyIssueA}, "dory on Studio Mac"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			peerClaim(f.s, keyIssueA)
			ctx := context.Background()
			if c.actorFleet != "" {
				ctx = actor.WithFleet(ctx, c.actorFleet)
			}
			c.req.Fleet, c.req.Harness = "work", "claude"
			_, lerr := f.s.Launch(ctx, c.req)
			want := "this issue already has a ship (" + c.holder + ")"
			if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseIssueHeld || lerr.HeldBy != "dory" || lerr.Msg != want {
				t.Fatalf("Launch = %+v, want a 409 %s held by dory: %q", lerr, launcher.CauseIssueHeld, want)
			}
		})
	}
}

func TestAdmiralBotsRefusalBodyDoesNotNameAnotherStationsShip(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerClaim(f.s, keyIssueA)
	req := httptest.NewRequest("POST", "/api/ships", strings.NewReader(`{"fleet":"work","harness":"claude","issues":["`+keyIssueA+`"]}`))
	rec := httptest.NewRecorder()
	f.s.serveLaunch(rec, req.WithContext(actor.WithFleet(req.Context(), "work")))
	wantRefusalBody(t, rec, map[string]string{"error": "this issue already has a ship (a ship in fleet Work on Studio Mac)",
		"cause": "issue_held", "held_station": "Studio Mac", "held_station_id": thereID})
	if strings.Contains(rec.Body.String(), "held_by") {
		t.Errorf("body %s, want no held_by", rec.Body)
	}
}

type issueOrder struct{ stubOrder }

func (issueOrder) Order(string, string) (text, title, repo, url, panel string, err *launcher.Error) {
	return "text", "title", "", keyIssueA, "p", nil
}

func TestAnOrderWhoseIssueThisStationHoldsIsNotSentToAnotherStation(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	f.s.Orders = issueOrder{}
	ownClaim(t, f, keyIssueA)
	_, lerr := f.s.ClaimOrder(launcher.OrderAsk{Source: "s", OrderID: "o9", Station: thereID, StationName: "Studio Mac"})
	if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseIssueHeld || lerr.HeldBy != "saltpaw" {
		t.Fatalf("ClaimOrder = %+v, want a 409 %s held by saltpaw", lerr, launcher.CauseIssueHeld)
	}
}

func TestAHandAnywaySendsAnOrderWhoseIssueThisStationHolds(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	f.s.Orders = issueOrder{}
	ownClaim(t, f, keyIssueA)
	claim, lerr := f.s.ClaimOrder(launcher.OrderAsk{Source: "s", OrderID: "o9", Station: thereID, StationName: "Studio Mac", Anyway: true})
	if lerr != nil {
		t.Fatalf("ClaimOrder = %+v, want the order claimed", lerr)
	}
	claim.Refused()
}

func TestAHandLaunchWithAnywayGetsPastAnotherStationsClaim(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	peerClaim(r.s, keyIssueA)
	r.wantHeld(t, func(q *launcher.Request) { q.Issues = []string{keyIssueA} }, Ship{Name: "dory on Studio Mac"})
	r.mustLaunch(t, func(q *launcher.Request) { q.Issues, q.Anyway = []string{keyIssueA}, true })
}

func TestAShipsOwnWakeIsNotRefusedByAnotherStationsClaim(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	const url = "https://github.com/acme/widgets/issues/3" // the issue r.moored's ship holds
	peerClaim(r.s, url)
	_, lerr := r.s.Launch(context.Background(), r.keyReq(func(q *launcher.Request) { q.Issues = []string{url} }))
	if lerr == nil || !strings.Contains(lerr.Msg, "on Studio Mac") {
		t.Fatalf("a fresh launch = %v, want it refused for Studio Mac's claim", lerr)
	}
	r.moored(t, 0)
	if _, lerr := r.s.Wake(context.Background(), "saltpaw", ""); lerr != nil {
		t.Fatalf("Wake = %v, want the ship's own round to launch", lerr)
	}
}

func sendOrder(f *mooredFixture, anyway bool) (launcher.OrderClaim, *launcher.Error) {
	return f.s.ClaimOrder(launcher.OrderAsk{Source: "s", OrderID: "o9", Station: thereID, StationName: "Studio Mac", Anyway: anyway})
}

func TestASentOrderHoldsItsIssueHereUntilItsLaunchEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(launcher.OrderClaim){
		"started":    func(c launcher.OrderClaim) { c.Sent("dory") },
		"refused":    func(c launcher.OrderClaim) { c.Refused() },
		"unanswered": func(c launcher.OrderClaim) { c.Unanswered() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			f.s.Orders = issueOrder{}
			claim, lerr := sendOrder(f, false)
			if lerr != nil {
				t.Fatalf("ClaimOrder = %+v, want the order claimed", lerr)
			}
			for _, anyway := range []bool{false, true} {
				wantClaimRefused(t, f, []string{otherSpelling}, anyway, "")
			}
			rec := launchPost(t, f.s, `{"fleet":"work","harness":"claude","anyway":true,"issues":["`+keyIssueA+`"]}`)
			wantRefusalBody(t, rec, map[string]string{"cause": "issue_held", "held_by": ""})
			end(claim)
			mustClaim(t, f, false, keyIssueA)()
		})
	}
}

func TestAnOrderWhoseIssueALaunchInFlightHoldsIsRefusedEvenAnywayAndLeavesThatClaim(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	f.s.Orders = issueOrder{}
	release := mustClaim(t, f, false, otherSpelling)
	for _, anyway := range []bool{false, true} {
		if _, lerr := sendOrder(f, anyway); lerr == nil || lerr.Cause != launcher.CauseIssueHeld || lerr.HeldBy != "" {
			t.Fatalf("ClaimOrder anyway %v = %+v, want %s with no ship", anyway, lerr, launcher.CauseIssueHeld)
		}
	}
	wantClaimRefused(t, f, []string{keyIssueA}, false, "")
	release()
	claim, lerr := sendOrder(f, false)
	if lerr != nil {
		t.Fatalf("ClaimOrder after the release = %+v, want the order claimed", lerr)
	}
	claim.Refused()
}

func TestAnOrderRefusedForAShipHereLeavesItsIssueFree(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	f.s.Orders = issueOrder{}
	ownClaim(t, f, keyIssueA)
	if _, lerr := sendOrder(f, false); lerr == nil {
		t.Fatal("ClaimOrder claimed an issue a ship here holds")
	}
	mustClaim(t, f, true, keyIssueA)()
}

func TestTheFleetOfAShipHereIsReadFromThisStationsList(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	ownClaim(t, f, keyIssueA)
	if got := f.s.ShipFleet("saltpaw"); got != "Work" {
		t.Errorf("ShipFleet(saltpaw) = %q, want Work", got)
	}
	if got := f.s.ShipFleet("nobody"); got != "" {
		t.Errorf("ShipFleet(nobody) = %q, want none", got)
	}
}
