package ships

// A pull request a paired station's moored ship carries is a soft claim across the group, like an issue.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
)

const peerPR = "https://github.com/acme/widgets/pull/7"

// peerShipWithPRs has station Studio Mac list the ship Dory in status carrying prs.
func peerShipWithPRs(s *Service, status string, prs ...string) {
	var carried []map[string]any
	for _, u := range prs {
		carried = append(carried, map[string]any{"url": u})
	}
	ship, _ := json.Marshal(map[string]any{"name": "Dory", "session": "dory", "fleet": "work", "fleet_name": "Work",
		"status": status, "prs": carried, "station": thereID})
	s.StationShips = func() []json.RawMessage { return []json.RawMessage{ship} }
	s.PairedStations = func() map[string]string { return map[string]string{thereID: "Studio Mac"} }
}

// orderPost is a hand launch of source s's order o1, the body My PRs sends.
func orderPost(t *testing.T, f *mooredFixture, orderURL, extra string) (code int, body string) {
	t.Helper()
	f.s.Orders = urlOrder{url: orderURL}
	rec := launchPost(t, f.s, `{"fleet":"work","harness":"claude","source":"s","order_id":"o1"`+extra+`}`)
	return rec.Code, rec.Body.String()
}

var prHeldByDory = map[string]string{"error": "this PR already has a ship (dory on Studio Mac)",
	"cause": "issue_held", "held_by": "dory", "held_station": "Studio Mac", "held_station_id": thereID}

func TestGroupClaimsHoldsAPullRequestAPeersMooredShipCarries(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerShipWithPRs(f.s, StatusMoored, peerPR)
	h, ok := f.s.GroupClaims()[urlKey(peerPR)]
	if !ok || h.Ship.Session != "dory" || h.Station != "Studio Mac" || h.StationID != thereID {
		t.Errorf("GroupClaims[%q] = %+v, %v; want dory on Studio Mac (%s)", urlKey(peerPR), h, ok, thereID)
	}
}

func TestAPeersUnderwayShipAddsNoPullRequestClaim(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerShipWithPRs(f.s, StatusUnderway, peerPR)
	if got := f.s.GroupClaims(); len(got) != 0 {
		t.Errorf("GroupClaims = %+v, want none: only a moored ship's PRs are claimed", got)
	}
	if code, body := orderPost(t, f, peerPR, ""); code == http.StatusConflict {
		t.Errorf("launch = %d %s, want no hold from an underway ship", code, body)
	}
}

func TestThisStationsOwnMooredPullRequestIsNotAGroupClaim(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	ownClaim(t, f, peerPR)
	if got := f.s.GroupClaims(); len(got) != 0 {
		t.Errorf("GroupClaims = %+v, want none: this station's PRs are not claimed", got)
	}
}

func TestAHandLaunchOfAPullRequestAPeersMooredShipCarriesIsRefusedNamingShipAndStation(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerShipWithPRs(f.s, StatusMoored, peerPR)
	code, body := orderPost(t, f, peerPR, "")
	if code != http.StatusConflict {
		t.Fatalf("launch = %d %s, want 409", code, body)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range prHeldByDory {
		if got[k] != want {
			t.Errorf("%s = %q, want %q (body %s)", k, got[k], want, body)
		}
	}
}

func TestAnotherStationsPullRequestClaimHoldsAnySpellingOfTheURL(t *testing.T) {
	t.Parallel()
	for name, url := range map[string]string{
		"case":        "https://GitHub.com/Acme/Widgets/pull/7",
		"leading 0":   "https://github.com/acme/widgets/pull/007",
		"fragment":    peerPR + "#issuecomment-1",
		"trailing /":  peerPR + "/",
		"files page":  peerPR + "/files",
		"commits tab": peerPR + "/commits",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			peerShipWithPRs(f.s, StatusMoored, peerPR)
			if code, body := orderPost(t, f, url, ""); code != http.StatusConflict || !strings.Contains(body, "dory on Studio Mac") {
				t.Errorf("launch on %s = %d %s, want 409 held by dory", url, code, body)
			}
		})
	}
}

func TestAHandLaunchWithAnywayGetsPastAnotherStationsPullRequestClaim(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	peerShipWithPRs(r.s, StatusMoored, peerPR)
	r.s.Orders = urlOrder{url: peerPR}
	order := func(q *launcher.Request) { q.Source, q.OrderID, q.Prompt = "s", "o1", "" }
	r.wantHeld(t, order, Ship{Name: "dory on Studio Mac"})
	r.mustLaunch(t, func(q *launcher.Request) { order(q); q.Anyway = true })
}

func TestNoUnattendedLaunchGetsPastAnotherStationsPullRequestClaim(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		actorFleet string
		req        launcher.Request
		holder     string
	}{
		"AdmiralBot": {"work", launcher.Request{Source: "s", OrderID: "o1", Anyway: true}, "a ship in fleet Work on Studio Mac"},
		"routine":    {"", launcher.Request{EventURL: peerPR, RoutineKey: "routine:r1", Anyway: true}, "dory on Studio Mac"},
		"event":      {"", launcher.Request{EventURL: peerPR}, "dory on Studio Mac"},
		"commitment": {"", launcher.Request{Source: "s", OrderID: "o1", CommitmentKey: "commitment:c1", ByFleet: "work", Anyway: true}, "a ship in fleet Work on Studio Mac"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			peerShipWithPRs(f.s, StatusMoored, peerPR)
			f.s.Orders = urlOrder{url: peerPR}
			ctx := context.Background()
			if c.actorFleet != "" {
				ctx = actor.WithFleet(ctx, c.actorFleet)
			}
			c.req.Fleet, c.req.Harness = "work", "claude"
			_, lerr := f.s.Launch(ctx, c.req)
			want := "this PR already has a ship (" + c.holder + ")"
			if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseIssueHeld || lerr.Msg != want {
				t.Fatalf("Launch = %+v, want a 409 %s: %q", lerr, launcher.CauseIssueHeld, want)
			}
		})
	}
}

func TestAShipsOwnWakeIsNotRefusedByAnotherStationsPullRequestClaim(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	peerShipWithPRs(r.s, StatusMoored, wakePR) // the PR r.moored's ship carries
	r.s.Orders = urlOrder{url: wakePR}
	r.wantHeld(t, func(q *launcher.Request) { q.Source, q.OrderID = "s", "o1" }, Ship{Name: "dory on Studio Mac"})
	r.moored(t, 0)
	if _, lerr := r.s.Wake(context.Background(), "saltpaw", ""); lerr != nil {
		t.Fatalf("Wake = %v, want the ship's own round to launch", lerr)
	}
}

// layeredOrder is a stack of PRs: its Stack is reviewStack and its layers are layerPRs.
type layeredOrder struct {
	urlOrder
	layerPRs []string
}

func (layeredOrder) Stack(source, id string) (int, string, bool) { return 12, reviewStack, true }

// StackPRs is the PR of each layer of the order's stack; the implementer may rename it with the interface it widens.
func (o layeredOrder) StackPRs(source, id string) []string { return o.layerPRs }

func TestAStackLaunchIsHeldWhenAnyLayerIsCarriedByAPeersMooredShip(t *testing.T) {
	t.Parallel()
	layers := []string{layerURL(5), layerURL(6), peerPR}
	f := claimRig(t)
	peerShipWithPRs(f.s, StatusMoored, peerPR)
	f.s.Orders = layeredOrder{urlOrder{url: layerURL(5)}, layers}
	rec := launchPost(t, f.s, `{"fleet":"work","harness":"claude","source":"s","order_id":"o1","stack":true}`)
	wantRefusalBody(t, rec, prHeldByDory)
}

func TestAStackLaunchWithAnywayGetsPastAPeersLayerClaim(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	layers := []string{layerURL(5), peerPR}
	peerShipWithPRs(r.s, StatusMoored, peerPR)
	r.s.Orders = layeredOrder{urlOrder{url: layerURL(5)}, layers}
	stack := func(q *launcher.Request) { q.Source, q.OrderID, q.Stack, q.Prompt = "s", "o1", true, "" }
	r.wantHeld(t, stack, Ship{Name: "dory on Studio Mac"})
	r.mustLaunch(t, func(q *launcher.Request) { stack(q); q.Anyway = true })
}

func TestMyPRsLaunchAnotherShipOnThisStationsOwnPullRequestStillLaunches(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.Orders = urlOrder{url: wakePR}
	order := func(q *launcher.Request) { q.Source, q.OrderID, q.Prompt = "s", "o1", "" }
	first := r.mustLaunch(t, order)
	r.wantHeld(t, order, first)
	r.mustLaunch(t, func(q *launcher.Request) { order(q); q.Anyway = true })
	if got := r.s.GroupClaims(); len(got) != 0 {
		t.Errorf("GroupClaims = %+v, want none: this station's PRs are not claimed", got)
	}
}
