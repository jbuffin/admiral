package ships

// A pull request a paired station's moored ship carries is a soft claim across the group, like an issue.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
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
	// The moored record's own URL is the PR the peer carries, so only the round exempts the wake.
	err := moor.Write(r.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Model: "opus",
		Skill: moor.Skill{Kind: "skill", Name: "review"}, Checkout: r.checkout, Source: "s", OrderID: "o1", Panel: "p",
		URL: wakePR, Title: "Fix it", PRs: []string{wakePR}, Resources: r.resources,
		Resume: "/commodore resume run-7", Round: 0, MooredAt: time.Now().UTC().Truncate(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()
	if _, lerr := r.s.Wake(context.Background(), "saltpaw", ""); lerr != nil {
		t.Fatalf("Wake = %v, want the ship's own round to launch", lerr)
	}
}

func TestACrossedShipsOwnWakeIsNotRefusedForAPullRequestAMooredShipHereCarries(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.StationOf = testStationOf
	r.moored(t, 0) // Saltpaw carries wakePR
	err := moor.Write(r.home, moor.Record{Name: "Barnacle Bo", Session: "barnacle-bo", Fleet: "work", Harness: "claude", Model: "opus",
		Skill: moor.Skill{Kind: "skill", Name: "review"}, Checkout: r.checkout, LaunchingStation: thereID, LaunchingFleet: "zulu",
		SentByStation: thereID, Source: "s", OrderID: "o1", OrderStation: thereID,
		URL: wakePR, PRs: []string{wakePR}, Resources: r.resources,
		Resume: "/commodore resume run-8", MooredAt: time.Now().UTC().Truncate(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()
	if _, lerr := r.s.Wake(context.Background(), "barnacle-bo", ""); lerr != nil {
		t.Fatalf("Wake = %v, want the ship's own round to launch", lerr)
	}
}

// layeredOrder is a stack of PRs: its Stack is reviewStack and its layers are layerPRs.
type layeredOrder struct {
	urlOrder
	layerPRs []string
}

func (layeredOrder) Stack(source, id string) (int, string, bool) { return 12, reviewStack, true }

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

func TestPRKeyReadsOnlyTheFirstPullRequestOfAShortURL(t *testing.T) {
	t.Parallel()
	if key, ok := PRKey(peerPR + "/files#diff"); !ok || key != urlKey(peerPR) {
		t.Errorf("PRKey(a PR's files page) = %q, %v, want the PR's key", key, ok)
	}
	many := strings.Repeat("https://github.com/acme/widgets/pull/1 ", 40)
	if len(many) <= maxPRKeyURL {
		t.Fatalf("the test string is %d bytes, want over %d", len(many), maxPRKeyURL)
	}
	if key, ok := PRKey(many); ok {
		t.Errorf("PRKey(a long run of PR URLs) = %q, want not a key", key)
	}
	if key, ok := PRKey(peerPR + strings.Repeat("x", maxPRKeyURL)); ok {
		t.Errorf("PRKey(an over-length URL) = %q, want not a key", key)
	}
	if key, ok := PRKey(peerPR + " https://github.com/acme/widgets/pull/8"); !ok || key != urlKey(peerPR) {
		t.Errorf("PRKey(two PR URLs) = %q, %v, want the first", key, ok)
	}
}

func TestALaunchWhoseTextNamesAPeersPullRequestMeetsTheClaim(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	peerShipWithPRs(f.s, StatusMoored, peerPR)
	ctx := actor.WithFleet(context.Background(), "work")
	_, lerr := f.s.Launch(ctx, launcher.Request{Fleet: "work", Harness: "claude", Text: "please review " + peerPR})
	want := "this PR already has a ship (a ship in fleet Work on Studio Mac)"
	if lerr == nil || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseIssueHeld || lerr.Msg != want {
		t.Fatalf("AdmiralBot Launch = %+v, want a 409 %s: %q", lerr, launcher.CauseIssueHeld, want)
	}
	rec := launchPost(t, f.s, `{"fleet":"work","harness":"claude","text":"look at `+peerPR+`"}`)
	wantRefusalBody(t, rec, prHeldByDory)
}

func TestAHandFreeformLaunchNamingAPeersPullRequestLaunchesWithAnyway(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	peerShipWithPRs(r.s, StatusMoored, peerPR)
	named := func(q *launcher.Request) { q.Text = "review " + peerPR }
	r.wantHeld(t, named, Ship{Name: "dory on Studio Mac"})
	r.mustLaunch(t, func(q *launcher.Request) { named(q); q.Anyway = true })
}

// A stack or PR order launched on another station arrives resolved, so its layers travel with it.
func TestAnOrderLaunchedOnThisStationFromAnotherChecksThePullRequestsItCarries(t *testing.T) {
	t.Parallel()
	for name, order := range map[string]launcher.SentOrder{
		"stack":     {Text: reviewStack, Title: "Stack #12", URL: reviewStack, Layers: []string{layerURL(5), peerPR}},
		"single PR": {Text: "review it", Title: "Review it", URL: peerPR},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			peerShipWithPRs(f.s, StatusMoored, peerPR)
			req := launcher.Request{Fleet: "work", Harness: "claude", Source: "s", OrderID: order.URL, OrderStation: thereID, Order: &order}
			_, lerr := f.s.Launch(context.Background(), req)
			if lerr == nil || lerr.Status != http.StatusConflict || lerr.Msg != prHeldByDory["error"] {
				t.Fatalf("Launch = %+v, want a 409 %q", lerr, prHeldByDory["error"])
			}
		})
	}
}

func TestAStackSentToAnotherStationCarriesItsLayersWithTheClaim(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	layers := []string{layerURL(5), peerPR}
	r.s.Orders = layeredOrder{urlOrder{url: layerURL(5)}, layers}
	got, lerr := r.s.ClaimOrder(launcher.OrderAsk{Source: "s", OrderID: "o1", Stack: true, Station: thereID, StationName: "Studio Mac"})
	if lerr != nil {
		t.Fatalf("ClaimOrder = %d %s, want the stack claimed", lerr.Status, lerr.Msg)
	}
	defer got.Refused()
	if got.Order.URL != reviewStack || !slices.Equal(got.Order.Layers, layers) {
		t.Errorf("claim order = url %q layers %q, want %q and %q", got.Order.URL, got.Order.Layers, reviewStack, layers)
	}
}

// fromStation is a launch the paired station sends this one, over either route it uses.
func fromStation(s *Service, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("X-Test-Station", thereID)
	rec := httptest.NewRecorder()
	s.serveLaunch(rec, req)
	return rec
}

const (
	plainRoute = "/api/v1/ships"
	fleetRoute = "/api/v1/ships?fleet_launch=1"
)

// ownMoored leaves this station a moored ship Saltpaw on an issue, carrying prs.
func ownMoored(t *testing.T, f *mooredFixture, reviewing []string, prs ...string) {
	t.Helper()
	err := moor.Write(f.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
		URL: keyIssueA, PRs: prs, Reviewing: reviewing, MooredAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAStationsLaunchIsRefusedForAPullRequestThisStationsMooredShipCarries(t *testing.T) {
	t.Parallel()
	const head = `{"fleet":"work","harness":"claude",`
	relayed := func(url, layers string) string {
		return head + `"source":"gh","order_id":"o9","order":{"text":"review it","title":"Review","url":"` + url + `","view":"v"` + layers + `}}`
	}
	prompt := head + `"text":"review ` + peerPR + `"}`
	for name, tc := range map[string]struct{ path, body string }{
		"an order it sends":                    {plainRoute, relayed(peerPR, "")},
		"a stack with the PR as a layer":       {plainRoute, relayed(layerURL(5), `,"layers":["`+layerURL(5)+`","`+peerPR+`"]`)},
		"a prompt naming it, across a link":    {plainRoute, prompt},
		"a prompt naming it, as a fleet's own": {fleetRoute, prompt},
		"a fleet launch of this station's own": {fleetRoute, head + `"source":"s","order_id":"o1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := claimRig(t)
			ownMoored(t, f, nil, peerPR)
			f.s.Orders, f.s.StationOf = urlOrder{url: peerPR}, testStationOf
			wantRefusalBody(t, fromStation(f.s, tc.path, tc.body), map[string]string{"error": "this PR already has a ship (Saltpaw)",
				"cause": "issue_held", "held_by": "saltpaw", "held_station": "", "held_station_id": ""})
		})
	}
}

func TestAPullRequestAMooredShipOnlyReviewsRefusesNoStationsLaunch(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	ownMoored(t, f, []string{peerPR}, peerPR)
	f.s.StationOf = testStationOf
	if rec := fromStation(f.s, plainRoute, `{"fleet":"work","harness":"claude","text":"review `+peerPR+`"}`); rec.Code == http.StatusConflict {
		t.Errorf("launch = %d %s, want no hold from a PR only reviewed", rec.Code, rec.Body)
	}
}

func TestAStationsLaunchOnACarriedPullRequestGetsThroughWithAnywayAsALocalOneDoes(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.StationOf = testStationOf
	r.moored(t, 0) // Saltpaw carries wakePR
	body := func(extra string) string {
		return `{"fleet":"work","harness":"claude","model":"opus","skill":{"kind":"none"},"dir":"` + r.checkout + `","text":"review ` + wakePR + `"` + extra + `}`
	}
	if rec := launchPost(t, r.s, body("")); rec.Code != http.StatusCreated {
		t.Errorf("launch made here = %d %s, want 201 as before", rec.Code, rec.Body)
	}
	wantRefusalBody(t, fromStation(r.s, fleetRoute, body("")), map[string]string{"cause": "issue_held", "held_by": "saltpaw"})
	if rec := fromStation(r.s, fleetRoute, body(`,"anyway":true`)); rec.Code != http.StatusCreated {
		t.Errorf("launch anyway = %d %s, want 201", rec.Code, rec.Body)
	}
}
