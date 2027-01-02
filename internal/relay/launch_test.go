package relay_test

// A launch on another station goes to it with that station's own fleet, and the link is made only once it worked.

import (
	"context"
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
	"github.com/jbuffin/admiral/internal/testnet"
)

const started = `{"session":"saltpaw","name":"Saltpaw"}`

// links is a group's links as the relay sees them: alpha is a fleet here, beta and gamma are on Barnacle.
type links struct {
	mu       sync.Mutex
	list     [][]auth.FleetRef
	refuse   string // why CheckLink refuses
	fail     string // why MakeLink fails
	checked  [][]auth.FleetRef
	made     [][]auth.FleetRef
	attempts int
}

func (l *links) LinkedFleet(station, fleet, other string) (string, []auth.FleetRef, bool) {
	for _, link := range l.list {
		if !slices.Contains(link, auth.FleetRef{Station: station, Fleet: fleet}) {
			continue
		}
		for _, f := range link {
			if f.Station == other {
				return f.Fleet, link, true
			}
		}
		return "", link, true
	}
	return "", nil, false
}

func (l *links) CheckLink(fleets []auth.FleetRef) (int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.checked = append(l.checked, slices.Clone(fleets))
	if l.refuse != "" {
		return http.StatusConflict, l.refuse
	}
	return 0, ""
}

func (l *links) MakeLink(fleets []auth.FleetRef) (string, int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts++
	if l.fail != "" {
		return "", http.StatusInternalServerError, l.fail
	}
	l.made = append(l.made, slices.Clone(fleets))
	return "fake-link-id", 0, ""
}

func (l *links) tries() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.attempts
}

func sameFleets(a, b []auth.FleetRef) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(f auth.FleetRef) bool { return !slices.Contains(b, f) })
}

func (l *links) wantChecked(t *testing.T, want ...[]auth.FleetRef) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.EqualFunc(l.checked, want, sameFleets) {
		t.Errorf("links checked = %v, want %v", l.checked, want)
	}
}

func (l *links) wantMade(t *testing.T, want ...[]auth.FleetRef) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.EqualFunc(l.made, want, sameFleets) {
		t.Errorf("links made = %v, want %v", l.made, want)
	}
}

func fleetOn(station, fleet string) auth.FleetRef {
	return auth.FleetRef{Station: station, Fleet: fleet}
}

func linkedToBarnacle() *links {
	return &links{list: [][]auth.FleetRef{{fleetOn(selfID, "alpha"), fleetOn(bID, "beta")}}}
}

// linkedElsewhere holds alpha in a link with no fleet on Barnacle.
func linkedElsewhere() *links {
	return &links{list: [][]auth.FleetRef{{fleetOn(selfID, "alpha"), fleetOn(aID, "delta")}}}
}

// linkStarts are the states a launch may add Barnacle's fleet from.
var linkStarts = map[string]func() *links{
	"no link yet":            func() *links { return &links{} },
	"linked elsewhere alone": linkedElsewhere,
}

func launchBoard(t *testing.T, b *station, l *links, set ...func(*relay.Relay)) *board {
	t.Helper()
	return newBoard(t, b, append([]func(*relay.Relay){func(r *relay.Relay) {
		r.Links = l
		r.Recents = &recents{}
		r.HasFleet = func(key string) bool { return key == "alpha" }
	}}, set...)...)
}

func launched(t *testing.T) *station {
	t.Helper()
	return newStation(t, answers(http.StatusCreated, "application/json", started))
}

func launchPath(station string) string { return "/api/stations/" + station + "/ships" }

// launchBody is the form's launch of fleet alpha; extra adds fields or replaces them.
func launchBody(t *testing.T, extra map[string]any) string {
	t.Helper()
	m := map[string]any{"fleet": "alpha", "harness": "claude", "dir": "/srv/widget", "text": "ahoy"}
	for k, v := range extra {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (bd *board) launch(t *testing.T, extra map[string]any, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	return bd.send(t, http.MethodPost, launchPath(bID), launchBody(t, extra), header...)
}

func answerFields(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("answered %d %.200s, want a JSON object", rec.Code, rec.Body)
	}
	return m
}

// calledOnce counts the calls already made, where waiting for one that never comes would only slow a failure.
func calledOnce(t *testing.T, s *station) {
	t.Helper()
	if n := len(s.calls); n != 1 {
		t.Errorf("the station got %d calls, want 1", n)
	}
}

// wantForwarded checks the one launch the station got, and that it named the station's fleet.
func wantForwarded(t *testing.T, b *station, fleet string) {
	t.Helper()
	wantForwardedWith(t, b, fleet, "")
}

// wantForwardedWith is wantForwarded for a call that carries query.
func wantForwardedWith(t *testing.T, b *station, fleet, query string) {
	t.Helper()
	if len(b.calls) == 0 {
		t.Error("the station was not called")
		return
	}
	got := b.one(t)
	var body map[string]any
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatalf("the station got %q, want a JSON object", got.body)
	}
	if got.method != http.MethodPost || got.path != "/api/v1/ships" || got.authorization != "Bearer "+boardToken ||
		got.cookie != "" || got.contentType != "application/json" || got.query != query {
		t.Errorf("the station got %+v, want a POST of /api/v1/ships with its token alone and query %q", got, query)
	}
	for k, want := range map[string]string{"fleet": fleet, "harness": "claude", "dir": "/srv/widget", "text": "ahoy"} {
		if body[k] != want {
			t.Errorf("the station got %s=%v, want %q", k, body[k], want)
		}
	}
	for _, k := range []string{"station_fleet", "link"} {
		if v, ok := body[k]; ok {
			t.Errorf("the station got %s=%v, which this station alone reads", k, v)
		}
	}
}

func TestALaunchReachesThePairedStationWithTheLinkedFleet(t *testing.T) {
	t.Parallel()
	b := newStation(t, answers(http.StatusCreated, "text/html", started))
	l := linkedToBarnacle()
	bd := launchBoard(t, b, l)
	rec := bd.launch(t, nil, "Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser")
	if rec.Code != http.StatusCreated || rec.Body.String() != started {
		t.Errorf("answered %d %.200s, want the station's 201 and ship", rec.Code, rec.Body)
	}
	if ct, sniff := rec.Header().Get("Content-Type"), rec.Header().Get("X-Content-Type-Options"); ct != "application/json" || sniff != "nosniff" {
		t.Errorf("served as %q, nosniff %q", ct, sniff)
	}
	wantForwarded(t, b, "beta")
	bd.bystander.none(t)
	wantNoLocal(t, bd)
	l.wantMade(t)
}

// The merge guard behind Local compares these two, so the browser's own must arrive.
func TestALaunchOnThisStationKeepsTheMergeTokenAndOrigin(t *testing.T) {
	t.Parallel()
	var got http.Header
	bd := launchBoard(t, launched(t), &links{}, func(r *relay.Relay) {
		r.Local = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Clone()
			w.WriteHeader(http.StatusCreated)
		})
	})
	rec := bd.send(t, http.MethodPost, launchPath(selfID), launchBody(t, nil),
		"X-Admiral-Merge-Token", "fake-token-merge", "Origin", "http://admiral.test")
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the local route's 201", rec.Code, rec.Body)
	}
	for name, want := range map[string]string{"X-Admiral-Merge-Token": "fake-token-merge", "Origin": "http://admiral.test"} {
		if v := got.Get(name); v != want {
			t.Errorf("the local route got %s %q, want %q", name, v, want)
		}
	}
}

func TestAOneOffStationFleetIsUsedAndLeavesTheLinkUnchanged(t *testing.T) {
	t.Parallel()
	b, l := launched(t), linkedToBarnacle()
	rec := launchBoard(t, b, l).launch(t, map[string]any{"station_fleet": "gamma"})
	if rec.Code != http.StatusCreated {
		t.Errorf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	wantForwarded(t, b, "gamma")
	l.wantMade(t)
}

// A launch this station refuses calls no station and makes no link.
func TestALaunchRefusedHereCallsNoStation(t *testing.T) {
	t.Parallel()
	none := func() *links { return &links{} }
	for name, c := range map[string]struct {
		links  *links
		extra  map[string]any
		status int
		code   string
		says   []string
	}{
		"no link":                       {none(), nil, http.StatusConflict, "link_needed", []string{"Barnacle"}},
		"no link and link not asked":    {none(), map[string]any{"station_fleet": "gamma"}, http.StatusConflict, "link_needed", []string{"Barnacle"}},
		"no link and no fleet chosen":   {none(), map[string]any{"link": true}, http.StatusConflict, "link_needed", []string{"Barnacle"}},
		"link without a fleet there":    {linkedElsewhere(), nil, http.StatusConflict, "link_needed", []string{"alpha", "Barnacle"}},
		"link without, one-off asked":   {linkedElsewhere(), map[string]any{"station_fleet": "gamma"}, http.StatusConflict, "link_needed", []string{"alpha", "Barnacle"}},
		"link without, no fleet chosen": {linkedElsewhere(), map[string]any{"link": true}, http.StatusConflict, "link_needed", []string{"alpha", "Barnacle"}},
		"new link beside the held one":  {linkedToBarnacle(), map[string]any{"station_fleet": "gamma", "link": true}, http.StatusConflict, "", nil},
		"station fleet in another link": {&links{refuse: "fleet gamma is already in another link"}, map[string]any{"station_fleet": "gamma", "link": true}, http.StatusConflict, "", []string{"gamma is already in another link"}},
		"fleet not here":                {linkedToBarnacle(), map[string]any{"fleet": "beta"}, http.StatusNotFound, "", nil},
		"on issues":                     {linkedToBarnacle(), map[string]any{"issues": []string{"https://github.com/acme/widget/issues/7"}}, http.StatusBadRequest, "", []string{"a launch claiming issues runs only on this station for now"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := launched(t)
			bd := launchBoard(t, b, c.links)
			rec := bd.launch(t, c.extra)
			msg := wantError(t, rec, c.status)
			for _, want := range c.says {
				if !strings.Contains(msg, want) {
					t.Errorf("the error %q doesn't say %q", msg, want)
				}
			}
			var body struct {
				Code string `json:"code"`
			}
			if c.code != "" && (json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Code != c.code) {
				t.Errorf("answered %.200s, want code %q", rec.Body, c.code)
			}
			b.none(t)
			bd.bystander.none(t)
			wantNoLocal(t, bd)
			c.links.wantMade(t)
		})
	}
}

func TestAConfirmedLinkIsMadeOnlyAfterTheStationStartedTheShip(t *testing.T) {
	t.Parallel()
	for name, start := range linkStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := start()
			triesAtLaunch := make(chan int, 1)
			b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
				triesAtLaunch <- l.tries()
				answers(http.StatusCreated, "application/json", started)(w, r)
			})
			rec := launchBoard(t, b, l).launch(t, map[string]any{"station_fleet": "gamma", "link": true})
			if rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
			}
			if n := <-triesAtLaunch; n != 0 {
				t.Errorf("the link was made %d times before the station answered", n)
			}
			wantForwarded(t, b, "gamma")
			pair := []auth.FleetRef{fleetOn(selfID, "alpha"), fleetOn(bID, "gamma")}
			l.wantChecked(t, pair)
			l.wantMade(t, pair)
			if got := answerFields(t, rec); got["session"] != "saltpaw" || got["link_error"] != nil {
				t.Errorf("answered %v, want the station's ship and no link_error", got)
			}
		})
	}
}

// A refusal of the fleet to add comes before anything is sent, and carries no code.
func TestAFleetInAnotherLinkIsNotAddedToTheHeldLink(t *testing.T) {
	t.Parallel()
	b, l := launched(t), linkedElsewhere()
	l.refuse = "fleet gamma is already in another link"
	bd := launchBoard(t, b, l)
	rec := bd.launch(t, map[string]any{"station_fleet": "gamma", "link": true})
	if msg := wantError(t, rec, http.StatusConflict); msg != "Barnacle: fleet gamma is already in another link" {
		t.Errorf("error = %q, want Barnacle's fleet named as taken", msg)
	}
	if code, ok := answerFields(t, rec)["code"]; ok {
		t.Errorf("answered code %v, want none", code)
	}
	b.none(t)
	bd.bystander.none(t)
	wantNoLocal(t, bd)
	l.wantChecked(t, []auth.FleetRef{fleetOn(selfID, "alpha"), fleetOn(bID, "gamma")})
	l.wantMade(t)
}

func TestAskingToLinkTheFleetAlreadyLinkedLaunchesAndMakesNoLink(t *testing.T) {
	t.Parallel()
	b, l := launched(t), linkedToBarnacle()
	l.fail = "fleet alpha is already in another link"
	rec := launchBoard(t, b, l).launch(t, map[string]any{"station_fleet": "beta", "link": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	wantForwarded(t, b, "beta")
	if n := l.tries(); n != 0 {
		t.Errorf("a link was asked for %d times, want none", n)
	}
	if got := answerFields(t, rec); got["session"] != "saltpaw" || got["link_error"] != nil {
		t.Errorf("answered %v, want the station's ship and no link_error", got)
	}
}

func TestALinkThatFailsAfterTheLaunchStillReportsTheShip(t *testing.T) {
	t.Parallel()
	for name, start := range linkStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, l := launched(t), start()
			l.fail = "could not save the links"
			rec := launchBoard(t, b, l).launch(t, map[string]any{"station_fleet": "gamma", "link": true})
			if rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want 201: the ship runs", rec.Code, rec.Body)
			}
			got := answerFields(t, rec)
			if why, _ := got["link_error"].(string); !strings.Contains(why, "could not save the links") || got["session"] != "saltpaw" {
				t.Errorf("answered %v, want the ship and why the link failed", got)
			}
		})
	}
}

func TestAStationsRefusalOfALaunchNamesItAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"refused": http.StatusBadRequest, "failed": http.StatusInternalServerError} {
		for from, start := range linkStarts {
			t.Run(name+", "+from, func(t *testing.T) {
				t.Parallel()
				b := newStation(t, answers(status, "application/json", `{"error":"no such directory","detail":"/srv/widget"}`))
				l := start()
				bd := launchBoard(t, b, l)
				rec := bd.launch(t, map[string]any{"station_fleet": "gamma", "link": true})
				if msg := wantError(t, rec, status); msg != "Barnacle: no such directory" {
					t.Errorf("error = %q, want %q", msg, "Barnacle: no such directory")
				}
				if got := answerFields(t, rec); got["detail"] != "/srv/widget" {
					t.Errorf("answered %v, want the station's other fields kept", got)
				}
				calledOnce(t, b)
				bd.bystander.none(t)
				wantNoLocal(t, bd)
				l.wantMade(t)
			})
		}
	}
}

func TestAStationRefusingTheTokenOnALaunchIsAGatewayError(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"unauthorized": http.StatusUnauthorized, "forbidden": http.StatusForbidden} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(status, "application/json", `{"error":"not paired"}`))
			l := &links{}
			bd := launchBoard(t, b, l)
			msg := wantError(t, bd.launch(t, map[string]any{"station_fleet": "gamma", "link": true}), http.StatusBadGateway)
			if !strings.Contains(msg, "Barnacle") {
				t.Errorf("the error %q doesn't name the station", msg)
			}
			calledOnce(t, b)
			bd.bystander.none(t)
			l.wantMade(t)
		})
	}
}

func TestALaunchThatTimesOutNamesTheStationAndIsNotRetried(t *testing.T) {
	t.Parallel()
	b, l := hangs(t), &links{}
	bd := launchBoard(t, b, l, func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
	msg := wantError(t, bd.launch(t, map[string]any{"station_fleet": "gamma", "link": true}), http.StatusGatewayTimeout)
	if !strings.Contains(msg, "Barnacle") {
		t.Errorf("the error %q doesn't name the station", msg)
	}
	b.one(t)
	bd.bystander.none(t)
	wantNoLocal(t, bd)
	l.wantMade(t)
}

// A clone may take 10 minutes, so a launch that asks for one is waited on for those and the slow limit's 3.
func TestOnlyALaunchThatClonesIsWaitedOnForTheCloneToo(t *testing.T) {
	t.Parallel()
	const slow, cloning = 3 * time.Minute, 13 * time.Minute
	ships, fleet, campaign := launchPath(bID), fleetLaunch(bID), fleetPath(bID, "campaigns/c1/launch")
	for name, c := range map[string]struct {
		path, body string
		want       time.Duration
	}{
		"a crossing launch":               {ships, launchBody(t, nil), slow},
		"a crossing launch that clones":   {ships, launchBody(t, map[string]any{"clone": true}), cloning},
		"a fleet's launch":                {fleet, `{"fleet":"their-work","harness":"claude","clone":false}`, slow},
		"a fleet's launch that clones":    {fleet, `{"fleet":"their-work","harness":"claude","clone":true}`, cloning},
		"a fleet's launch spelling Clone": {fleet, `{"fleet":"their-work","harness":"claude","Clone":true}`, cloning},
		"a campaign child":                {campaign, `{"harness":"claude"}`, slow},
		"a campaign child that clones":    {campaign, `{"harness":"claude","clone":true}`, cloning},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var waited time.Duration
			bd := launchBoard(t, launched(t), linkedToBarnacle(), func(r *relay.Relay) {
				r.Deadline = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
					waited = d
					return context.WithCancel(parent)
				}
			})
			if rec := bd.send(t, http.MethodPost, c.path, c.body); rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
			}
			if waited != c.want {
				t.Errorf("waited %v on the station, want %v", waited, c.want)
			}
		})
	}
}

// A launch may clone, so it has the slow timeout.
func TestALaunchDoesNotUseTheShortTimeout(t *testing.T) {
	t.Parallel()
	bd := launchBoard(t, launched(t), linkedToBarnacle(), func(r *relay.Relay) { r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce })
	if rec := bd.launch(t, nil); rec.Code != http.StatusCreated {
		t.Errorf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
	}
}

func TestALaunchForAStationThatCannotBeAskedSaysSo(t *testing.T) {
	t.Parallel()
	offline := testnet.DroppedURL(t)
	joining := func(r *relay.Relay) {
		stations := &paired{}
		stations.set(auth.PairedStation{ID: bID, Name: "Barnacle", URL: offline})
		r.Stations = stations
	}
	for name, c := range map[string]struct {
		target string
		set    []func(*relay.Relay)
		status int
		says   string
	}{
		"unpaired": {strings.Repeat("c", 32), nil, http.StatusNotFound, "no such station"},
		"joining":  {bID, []func(*relay.Relay){joining}, http.StatusServiceUnavailable, "join"},
		"offline":  {bID, nil, http.StatusBadGateway, "Barnacle"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bd := launchBoard(t, &station{url: offline}, linkedToBarnacle(), c.set...)
			msg := wantError(t, bd.send(t, http.MethodPost, launchPath(c.target), launchBody(t, nil)), c.status)
			if !strings.Contains(msg, c.says) {
				t.Errorf("the error %q doesn't say %q", msg, c.says)
			}
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestALaunchsRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	elsewhere := okStation(t)
	b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.url+"/stolen", http.StatusTemporaryRedirect)
	})
	rec := launchBoard(t, b, linkedToBarnacle()).launch(t, nil)
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" {
		t.Errorf("answered %d (Location %q), want the 307 alone", rec.Code, rec.Header().Get("Location"))
	}
	calledOnce(t, b)
	elsewhere.none(t)
}

func TestALaunchForThisStationsOwnIDIsServedHere(t *testing.T) {
	t.Parallel()
	b := launched(t)
	bd := launchBoard(t, b, &links{})
	body := launchBody(t, map[string]any{"source": "gh", "issues": []string{"u"}, "station_fleet": "gamma", "link": true})
	rec := bd.send(t, http.MethodPost, launchPath(selfID), body)
	if rec.Code != http.StatusTeapot {
		t.Errorf("answered %d %.200s, want the local route's answer", rec.Code, rec.Body)
	}
	want := seen{method: http.MethodPost, path: "/api/ships", body: body}
	if len(bd.local) != 1 || bd.local[0] != want {
		t.Errorf("the local route got %+v, want %+v", bd.local, want)
	}
	b.none(t)
}

func TestAStationCannotLaunchThroughThisOne(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{"another station": bID, "this one": selfID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := launched(t)
			bd := launchBoard(t, b, linkedToBarnacle())
			wantError(t, bd.send(t, http.MethodPost, launchPath(target), launchBody(t, nil), "X-Test-Station", aID), http.StatusForbidden)
			b.none(t)
			wantNoLocal(t, bd)
		})
	}
}

// Only the launch lists' own dirs route reads a body for an order.
func TestAShipRoutesBodyIsNotCheckedForAnOrder(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	const body = `{"text":"ahoy","source":"gh","order_id":"7"}`
	rec := newBoard(t, b).send(t, http.MethodPost, shipRoute(bID, "messages"), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
	if got := b.one(t); got.body != body {
		t.Errorf("the station got %q, want %q", got.body, body)
	}
}

// The running station records the launching fleet from this one's word alone, so a browser's own value never goes on.
func TestALaunchNamesTheLaunchingFleetAndDropsAnyBrowserSentOne(t *testing.T) {
	t.Parallel()
	b := launched(t)
	rec := launchBoard(t, b, linkedToBarnacle()).launch(t, map[string]any{
		"launching_fleet": "forged-fleet", "Launching_Station": "forged-station", "launching_station": "forged-station"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(b.one(t).body), &body); err != nil {
		t.Fatalf("the station got %q, want a JSON object", b.one(t).body)
	}
	if body["launching_fleet"] != "alpha" {
		t.Errorf("the station got launching_fleet=%v, want the asked fleet alpha", body["launching_fleet"])
	}
	for k := range body {
		if strings.EqualFold(k, "launching_station") {
			t.Errorf("the station got %s=%v, want none: it learns the launching station from the token", k, body[k])
		}
	}
}
