package relay_test

// A fleet's routes are answered by the station that has the fleet, through this one.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

type fleetCall struct {
	method, path, body string
}

// fleetCalls are written as the owning station's own routes, without the /api prefix.
func fleetCalls() []fleetCall {
	const j = `{"text":"ahoy"}`
	get := func(p string) fleetCall { return fleetCall{http.MethodGet, p, ""} }
	post := func(p string) fleetCall { return fleetCall{http.MethodPost, p, j} }
	put := func(p string) fleetCall { return fleetCall{http.MethodPut, p, j} }
	del := func(p string) fleetCall { return fleetCall{http.MethodDelete, p, ""} }
	// act is a POST whose owning route reads no body.
	act := func(p string) fleetCall { return fleetCall{http.MethodPost, p, ""} }
	// delWith is a DELETE whose owning route reads a body.
	delWith := func(p string) fleetCall { return fleetCall{http.MethodDelete, p, j} }
	return []fleetCall{
		get("chat/their-work/session"), get("chat/their-work/commitments"), get("chat/their-work/notes"), get("chat/their-work/instructions"),
		post("chat/their-work/messages"), act("chat/their-work/interrupt"), act("chat/their-work/new"),
		act("chat/their-work/restart"), act("chat/their-work/start"),
		post("chat/their-work/questions/q1/answer"), post("chat/their-work/need-cards/card1/answer"),
		act("chat/their-work/notes/n1/promote"),
		del("chat/their-work/commitments/c1"), del("chat/their-work/notes/n1"), put("chat/their-work/instructions"),

		get("fleets/their-work/routines"), post("fleets/their-work/routines"), post("fleets/their-work/routines/draft"),
		put("fleets/their-work/routines/r1"), del("fleets/their-work/routines/r1"),
		act("fleets/their-work/routines/r1/on"), act("fleets/their-work/routines/r1/off"), post("fleets/their-work/routines/r1/mute"),
		get("fleets/their-work/routines/r1/runs"), get("fleets/their-work/routines/r1/runs/t1"),
		act("fleets/their-work/routines/r1/runs/t1/promote"), act("fleets/their-work/routines/r1/runs/t1/undo"),
		get("fleets/their-work/routine-drafts/d1"),

		get("fleets/their-work/hold-fire"), act("fleets/their-work/hold-fire/on"), act("fleets/their-work/hold-fire/off"),
		act("fleets/their-work/worker-ships/stop"), act("hold-fire/on"), act("hold-fire/off"), act("worker-ships/stop"),
		post("launch-orders/commodore"),

		get("fleets/their-work/standing-orders"), put("fleets/their-work/standing-orders"),
		post("fleets/their-work/standing-orders/draft"), post("fleets/their-work/standing-orders/copy"),

		get("fleets/their-work/missions/dropped"), post("fleets/their-work/missions/dropped/mission-0123456789abcdef/restore"),

		get("campaigns"), get("campaigns/k1"), post("campaigns"), post("campaigns/create"),
		post("campaigns/k1/launch"), act("campaigns/k1/unfollow"),
		put("campaigns/k1/max-ships"), put("campaigns/k1/override"), put("campaigns/k1/work-repo"), put("campaigns/order"),
		get("fleets/their-work/campaigns/search?q=a+b&page=2"), post("fleets/their-work/campaigns/draft"),
		get("fleets/their-work/drafting?dir=%2Fwork%2Fwidgets"), put("fleets/their-work/drafting"),

		get("sources"), get("sources/gh/page"), get("sources/gh/schema"), get("sources/gh/repos"), get("sources/gh/pr?url=x"),
		get("sources/gh/rows/row1"),
		act("sources/gh/rows/row1/actions/go/form"), post("sources/gh/rows/row1/actions/go/run"),
		act("sources/gh/notices/n1/actions/go/form"), post("sources/gh/notices/n1/actions/go/run"),
		get("sources/gh/rows/row1/actions/go/launch"),
		get("sources/gh/rows/row1/actions/go/message"), post("sources/gh/rows/row1/actions/go/message"),
		post("sources/gh/orders"), post("sources/gh/refresh"), act("sources/gh/page/refresh"),
		post("sources/gh/search-count"), act("sources/gh/connection/check"),
		post("moored/refresh"),
		put("sources/gh/orders/o1"), del("sources/gh/orders/o1"),
		get("sources/gh/settings"), put("sources/gh"), act("sources/gh/restart"), del("sources/gh"), post("sources"), get("plugins"),
		get("config"), get("fleets/their-work/repos"),
		put("fleets/their-work"), put("default-fleet"),

		get("fleets/their-work/crew"), get("fleets/their-work/crew/skills"), post("fleets/their-work/crew/draft"),
		post("fleets/their-work/crew/members"), put("fleets/their-work/crew/members/ada"), del("fleets/their-work/crew/members/ada"),
		act("fleets/their-work/crew/members/ada/customize"), post("fleets/their-work/crew/members/ada/rename"),
		act("fleets/their-work/crew/members/ada/make-mine"), post("fleets/their-work/crew/notes"),
		act("fleets/their-work/crew/notes/consolidate"), get("fleets/their-work/crew/notes/change"),

		post("fleets/their-work/crew/imports/preview"), post("fleets/their-work/crew/imports"), put("fleets/their-work/crew/sources"),
		get("fleets/their-work/crew/sources/acme/crew"),
		post("fleets/their-work/missions/imports/preview"), post("fleets/their-work/missions/imports"), get("fleets/their-work/missions/sources/acme/plans"), get("fleets/their-work/crew/updates"),
		act("fleets/their-work/crew/members/ada/update/preview"), post("fleets/their-work/crew/members/ada/update"),
		get("fleets/their-work/crew/sharing"), post("fleets/their-work/crew/sharing/repo"),
		act("fleets/their-work/crew/members/ada/share/preview"), post("fleets/their-work/crew/members/ada/share"),
		get("fleets/their-work/crew/published/ada"), delWith("fleets/their-work/crew/published/ada"),
		get("fleets/their-work/missions/sharing"), post("fleets/their-work/missions/sharing/repo"),
		act("fleets/their-work/missions/sweep/share/preview"), post("fleets/their-work/missions/sweep/share"),
		act("fleets/their-work/missions/sweep/make-mine"),
		get("fleets/their-work/missions/updates"), act("fleets/their-work/missions/sweep/update/preview"), post("fleets/their-work/missions/sweep/update"),
		get("fleets/their-work/missions/published/sweep"), delWith("fleets/their-work/missions/published/sweep"),

		get("fleets/their-work/missions"), post("fleets/their-work/missions"), put("fleets/their-work/missions/sweep"),
		post("fleets/their-work/missions/sweep/rename"), post("fleets/their-work/missions/draft"), delWith("fleets/their-work/missions/sweep"),
		put("fleets/their-work/missions/broken/Foo.md"), delWith("fleets/their-work/missions/broken/Foo.md"),

		get("fleets/their-work/allow-rules"), post("fleets/their-work/allow-rules/remove"), post("fleets/their-work/allow-rules/skipped/remove"),
		get("usage?fleet=their-work"),
		get("harness-capabilities"), post("harness-capabilities/check"),
	}
}

func fleetPath(station, rest string) string { return "/api/stations/" + station + "/" + rest }

// calledWith is the one call b has had, or nil when the relay never made it, so a missing route fails at once.
func calledWith(t *testing.T, b *station) *seen {
	t.Helper()
	if len(b.calls) == 0 {
		return nil
	}
	got := b.one(t)
	return &got
}

func TestAFleetRouteIsAnsweredByTheStationThatHasTheFleet(t *testing.T) {
	t.Parallel()
	for _, c := range fleetCalls() {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, fleetPath(bID, c.path), c.body,
				"Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser")
			if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
				t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
			got := calledWith(t, b)
			if got == nil {
				t.Fatal("the station was not called")
			}
			path, query, _ := strings.Cut(c.path, "?")
			if got.method != c.method || got.path != "/api/v1/"+path || got.query != query || got.body != c.body {
				t.Errorf("the station got %s %s?%s %q, want %s /api/v1/%s?%s %q",
					got.method, got.path, got.query, got.body, c.method, path, query, c.body)
			}
			if got.authorization != "Bearer "+boardToken || got.cookie != "" {
				t.Errorf("the station got authorization %q cookie %q, want its token alone", got.authorization, got.cookie)
			}
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestAFleetRouteNamingThisStationIsAnsweredHere(t *testing.T) {
	t.Parallel()
	for _, c := range fleetCalls() {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, fleetPath(selfID, c.path), c.body)
			path, query, _ := strings.Cut(c.path, "?")
			want := seen{method: c.method, path: "/api/" + path, query: query, body: c.body}
			if rec.Code != http.StatusTeapot || len(bd.local) != 1 || bd.local[0] != want {
				t.Errorf("answered %d, this station's routes got %+v, want %+v", rec.Code, bd.local, want)
			}
			b.none(t)
		})
	}
}

func TestAFleetRouteThatCannotBeRelayedCallsNoOne(t *testing.T) {
	t.Parallel()
	const joining = "cccccccccccccccccccccccccccccccc"
	for name, c := range map[string]struct {
		station string
		header  []string
		status  int
	}{
		"an unknown station":       {"dddddddddddddddddddddddddddddddd", nil, http.StatusNotFound},
		"a call from a station":    {bID, []string{"X-Test-Station", aID}, http.StatusForbidden},
		"a station asking of here": {selfID, []string{"X-Test-Station", aID}, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, http.MethodGet, fleetPath(c.station, "chat/their-work/session"), "", c.header...)
			msg := wantError(t, rec, c.status)
			if c.status == http.StatusNotFound && msg != "no such station" {
				t.Errorf("error = %q, want no such station", msg)
			}
			b.none(t)
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
	t.Run("a station that hasn't finished joining", func(t *testing.T) {
		t.Parallel()
		b := okStation(t)
		bd := newBoard(t, b, func(r *relay.Relay) {
			stations := &paired{}
			stations.set(auth.PairedStation{ID: joining, Name: "Barnacle", URL: b.url})
			r.Stations = stations
		})
		msg := wantError(t, bd.send(t, http.MethodGet, fleetPath(joining, "config"), ""), http.StatusServiceUnavailable)
		if !strings.Contains(msg, "hasn't finished joining") {
			t.Errorf("error = %q, want it to say the station hasn't finished joining", msg)
		}
		b.none(t)
	})
}

func TestADotNameInAFleetRouteCallsNoOne(t *testing.T) {
	t.Parallel()
	for _, c := range []fleetCall{
		{http.MethodGet, "chat/%s/session", ""},
		{http.MethodPost, "chat/w/questions/%s/answer", `{}`},
		{http.MethodPost, "chat/w/need-cards/%s/answer", `{}`},
		{http.MethodDelete, "chat/w/notes/%s", ""},
		{http.MethodGet, "fleets/%s/routines", ""},
		{http.MethodGet, "fleets/w/routines/%s/runs", ""},
		{http.MethodGet, "fleets/w/routines/r1/runs/%s", ""},
		{http.MethodGet, "campaigns/%s", ""},
		{http.MethodGet, "sources/%s/page", ""},
		{http.MethodGet, "sources/gh/rows/%s", ""},
		{http.MethodPost, "sources/gh/rows/row1/actions/%s/run", `{}`},
		{http.MethodPost, "sources/gh/notices/%s/actions/go/run", `{}`},
		{http.MethodGet, "plugins/%s/icon", ""},
	} {
		for _, dot := range []string{"%2E", "%2E%2E"} {
			path := strings.Replace(c.path, "%s", dot, 1)
			t.Run(c.method+" "+path, func(t *testing.T) {
				t.Parallel()
				for _, id := range []string{bID, selfID} {
					b := okStation(t)
					bd := newBoard(t, b)
					wantError(t, bd.send(t, c.method, fleetPath(id, path), c.body), http.StatusNotFound, http.StatusBadRequest)
					b.none(t)
					wantNoLocal(t, bd)
				}
			})
		}
	}
}

func TestAPathValueInAFleetRouteStaysOneSegment(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	rec := bd.send(t, http.MethodGet, fleetPath(bID, "sources/gh/rows/acme%2Fwidget%3F1"), "")
	got := calledWith(t, b)
	if got == nil {
		t.Fatalf("answered %d %.200s without calling the station", rec.Code, rec.Body)
	}
	if got.path != "/api/v1/sources/gh/rows/acme%2Fwidget%3F1" || got.query != "" {
		t.Errorf("the station got %s?%s, want the row id kept as one escaped segment", got.path, got.query)
	}
}

// A route left out of the table never reaches the station; the relayed one beside it shows the table is there.
func TestARouteOutsideTheFleetTableNeverReachesTheStation(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	if rec := bd.send(t, http.MethodGet, fleetPath(bID, "chat/their-work/commitments"), ""); rec.Code != http.StatusOK {
		t.Fatalf("the relayed commitments list answered %d %.200s", rec.Code, rec.Body)
	}
	b.one(t)
	for _, c := range []fleetCall{
		{http.MethodPut, "source-order", `{}`},
		{http.MethodPost, "fleets/their-work/campaign-drafts", `{}`},
		{http.MethodPost, "chat/questions", `{}`},
		{http.MethodPost, "chat/notes", `{}`},
		{http.MethodGet, "worker-ships/stop", ""},
		{http.MethodPost, "hold-fire/pause", ""},
	} {
		rec := bd.send(t, c.method, fleetPath(bID, c.path), c.body)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want it refused as no route here", c.method, c.path, rec.Code)
		}
		b.none(t)
	}
}

// Each cap is the largest body the owning route reads.
func TestAFleetRouteRelaysABodyAsLargeAsTheStationReads(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path string
		size         int
	}{
		{http.MethodPost, "chat/w/messages", 1 << 20},
		{http.MethodPost, "chat/w/questions/q1/answer", 1 << 20},
		{http.MethodPost, "chat/w/need-cards/card1/answer", 1 << 20},
		{http.MethodPut, "chat/w/instructions", 16 << 10},
		{http.MethodPost, "fleets/w/routines", 1 << 20},
		{http.MethodPut, "fleets/w/standing-orders", 1 << 20},
		{http.MethodPost, "campaigns", 1 << 20},
		{http.MethodPut, "campaigns/order", 1 << 20},
		{http.MethodPost, "sources/gh/orders", 1 << 20},
		{http.MethodPut, "sources/gh", 1 << 20},
		{http.MethodPost, "sources", 1 << 20},
		{http.MethodPost, "fleets/w/crew/members", 1 << 20},
		{http.MethodPut, "fleets/w/crew/members/ada", 1 << 20},
		{http.MethodPost, "fleets/w/crew/draft", 1 << 20},
		{http.MethodPost, "fleets/w/missions/draft", 1 << 20},
		{http.MethodPost, "sources/gh/rows/row1/actions/go/run", 1 << 20},
		{http.MethodPost, "sources/gh/notices/n1/actions/go/run", 1 << 20},
		{http.MethodPost, "sources/gh/rows/row1/actions/go/message", 64 << 10},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			body := jsonOf(c.size)
			if rec := bd.send(t, c.method, fleetPath(bID, c.path), body); rec.Code != http.StatusOK {
				t.Fatalf("a %d byte body answered %d %.200s", c.size, rec.Code, rec.Body)
			}
			if got := calledWith(t, b); got == nil || got.body != body {
				t.Errorf("the station did not get the whole body")
			}
			wantError(t, bd.send(t, c.method, fleetPath(bID, c.path), jsonOf(32<<20)), http.StatusRequestEntityTooLarge)
			b.none(t)
		})
	}
}

func TestAFleetRouteTakesAnAnswerAsLargeAsTheStationGives(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		path   string
		size   int
		status int
	}{
		"a source page past the list cap": {"sources/gh/page", 2 << 20, http.StatusOK},
		"a long chat session":             {"chat/w/session", 4 << 20, http.StatusOK},
		"a crew past the list cap":        {"fleets/w/crew", 4 << 20, http.StatusOK},
		"a full missions folder":          {"fleets/w/missions", 4 << 20, http.StatusOK},
		"a full dropped missions list":    {"fleets/w/missions/dropped", 4 << 20, http.StatusOK},
		"a list past its cap":             {"sources", 2 << 20, http.StatusBadGateway},
		"a crew skills list past its cap": {"fleets/w/crew/skills", 2 << 20, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := jsonOf(c.size)
			bd := newBoard(t, newStation(t, answers(http.StatusOK, "application/json", body)))
			rec := bd.send(t, http.MethodGet, fleetPath(bID, c.path), "")
			if rec.Code != c.status {
				t.Fatalf("answered %d %.200s, want %d", rec.Code, rec.Body, c.status)
			}
			if c.status == http.StatusOK && rec.Body.String() != body {
				t.Errorf("got %d bytes of the station's %d", rec.Body.Len(), len(body))
			}
		})
	}
}

func TestASlowFleetRouteDoesNotUseTheShortTimeout(t *testing.T) {
	t.Parallel()
	for _, c := range []fleetCall{
		{http.MethodPost, "sources/gh/rows/row1/actions/go/run", `{}`},
		{http.MethodPost, "sources/gh/notices/n1/actions/go/run", `{}`},
		{http.MethodPost, "campaigns/create", `{}`},
		{http.MethodGet, "campaigns/k1", ""},
		{http.MethodPost, "fleets/w/routines/draft", `{}`},
		{http.MethodPost, "fleets/w/campaigns/draft", `{}`},
		{http.MethodPost, "fleets/w/standing-orders/draft", `{}`},
		{http.MethodPost, "chat/w/new", ""},
		{http.MethodPost, "chat/w/start", ""},
		{http.MethodPost, "chat/w/need-cards/c1/answer", `{}`},
		{http.MethodPost, "fleets/w/routines/r1/runs/t1/promote", ""},
		{http.MethodPost, "fleets/w/routines/r1/runs/t1/undo", ""},
		{http.MethodPost, "campaigns", `{}`},
		{http.MethodPost, "campaigns/k1/launch", `{}`},
		{http.MethodGet, "fleets/w/campaigns/search", ""},
		{http.MethodPost, "fleets/w/crew/draft", `{}`},
		{http.MethodPost, "fleets/w/missions/draft", `{}`},
		{http.MethodPost, "fleets/w/crew/imports/preview", `{}`},
		{http.MethodPost, "fleets/w/crew/imports", `{}`},
		{http.MethodGet, "fleets/w/crew/sources/acme/crew", ""},
		{http.MethodPost, "fleets/w/missions/imports/preview", `{}`}, {http.MethodPost, "fleets/w/missions/imports", `{}`}, {http.MethodGet, "fleets/w/missions/sources/acme/plans", ""},
		{http.MethodGet, "fleets/w/crew/updates", ""},
		{http.MethodPost, "fleets/w/crew/members/ada/update/preview", ""},
		{http.MethodPost, "fleets/w/crew/members/ada/update", `{}`},
		{http.MethodGet, "fleets/w/missions/updates", ""},
		{http.MethodPost, "fleets/w/missions/sweep/update/preview", ""},
		{http.MethodPost, "fleets/w/missions/sweep/update", `{}`},
		{http.MethodGet, "fleets/w/crew/sharing", ""},
		{http.MethodPost, "fleets/w/crew/sharing/repo", `{}`},
		{http.MethodPost, "fleets/w/crew/members/ada/share/preview", ""},
		{http.MethodPost, "fleets/w/crew/members/ada/share", `{}`},
		{http.MethodGet, "fleets/w/crew/published/ada", ""},
		{http.MethodDelete, "fleets/w/crew/published/ada", `{}`},
		{http.MethodGet, "fleets/w/missions/sharing", ""},
		{http.MethodPost, "fleets/w/missions/sharing/repo", `{}`},
		{http.MethodPost, "fleets/w/missions/sweep/share/preview", ""},
		{http.MethodPost, "fleets/w/missions/sweep/share", `{}`},
		{http.MethodGet, "fleets/w/missions/published/sweep", ""},
		{http.MethodDelete, "fleets/w/missions/published/sweep", `{}`},
		{http.MethodPost, "fleets/w/worker-ships/stop", ""},
		{http.MethodPost, "worker-ships/stop", ""},
		{http.MethodPost, "launch-orders/commodore", `{}`},
		{http.MethodPost, "harness-capabilities/check", `{"fleet":"w","harness":"claude"}`},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			t.Parallel()
			bd := newBoard(t, okStation(t), func(r *relay.Relay) { r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce })
			if rec := bd.send(t, c.method, fleetPath(bID, c.path), c.body); rec.Code != http.StatusOK {
				t.Errorf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
		})
	}
}

// The peer's probe run outlasts the relay's wait, so the 504 is the relay's and the page repeats the call to join the run.
func TestAProbeRunThatOutlastsTheSlowBudgetIsAGatewayTimeout(t *testing.T) {
	t.Parallel()
	b := hangs(t)
	bd := newBoard(t, b, func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
	wantError(t, bd.send(t, http.MethodPost, fleetPath(bID, "harness-capabilities/check"), `{"fleet":"w","harness":"claude"}`), http.StatusGatewayTimeout)
	if got := calledWith(t, b); got == nil || got.method != http.MethodPost || got.path != "/api/v1/harness-capabilities/check" {
		t.Errorf("the station got %+v, want the probe run", got)
	}
}

func fleetLaunch(station string) string { return fleetPath(station, "fleet-launch") }

func TestALaunchInAnotherStationsFleetIsThatStationsOwnLaunch(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		// The fleet key is one this station lacks, and nothing is rewritten.
		"by hand":              `{ "fleet":"their-work","harness":"claude","dir":"/srv/widget","text":"ahoy","later":1}`,
		"from an order":        `{"fleet":"their-work","harness":"claude","dir":"/srv/widget","source":"gh","order_id":"o1"}`,
		"with auto_merge off":  `{"fleet":"their-work","harness":"claude","dir":"/srv/widget","auto_merge":false}`,
		"from an order's list": `{"fleet":"their-work","harness":"claude","dir":"/srv/widget","issues":["acme/widget#1"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := launched(t)
			l := linkedToBarnacle()
			bd := launchBoard(t, b, l, func(r *relay.Relay) { r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce })
			rec := bd.send(t, http.MethodPost, fleetLaunch(bID), body, "Cookie", "admiral=fake-cookie-browser")
			if rec.Code != http.StatusCreated || rec.Body.String() != started {
				t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
			}
			got := calledWith(t, b)
			if got == nil {
				t.Fatal("the station was not called")
			}
			want := seen{http.MethodPost, "/api/v1/ships", "fleet_launch=1", "Bearer " + boardToken, "", "application/json", body}
			if *got != want {
				t.Errorf("the station got %+v, want %+v", *got, want)
			}
			if l.tries() != 0 {
				t.Errorf("a link was made for a launch that does not cross")
			}
		})
	}
}

func TestAFleetLaunchThatTimesOutNamesTheStation(t *testing.T) {
	t.Parallel()
	b := hangs(t)
	bd := launchBoard(t, b, &links{}, func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
	rec := bd.send(t, http.MethodPost, fleetLaunch(bID), `{"fleet":"their-work","harness":"claude","dir":"/srv/widget"}`)
	if msg := wantError(t, rec, http.StatusGatewayTimeout); msg != "Barnacle did not answer in time" {
		t.Errorf("error = %q, want the station named", msg)
	}
	b.one(t)
	bd.bystander.none(t)
	wantNoLocal(t, bd)
}

func TestALaunchInAFleetNamingThisStationIsThisStationsLaunch(t *testing.T) {
	t.Parallel()
	b := launched(t)
	bd := launchBoard(t, b, &links{})
	body := `{"fleet":"alpha","harness":"claude","dir":"/srv/widget"}`
	rec := bd.send(t, http.MethodPost, fleetLaunch(selfID), body)
	want := seen{method: http.MethodPost, path: "/api/ships", body: body}
	if rec.Code != http.StatusTeapot || len(bd.local) != 1 || bd.local[0] != want {
		t.Errorf("answered %d %.200s, this station's routes got %+v, want %+v", rec.Code, rec.Body, bd.local, want)
	}
	b.none(t)
}

// The other station matches keys in any case, so the guard does too.
func TestALaunchInAnotherStationsFleetWithAutoMergeIsGuardedAndForwardedIntact(t *testing.T) {
	t.Parallel()
	launch := route{http.MethodPost, "fleet-launch"}
	for _, fields := range []string{
		`"auto_merge":true`,
		`"Auto_Merge":true`,
		`"AUTO_MERGE":true`,
		`"auto_merge":true,"auto_merge":null`,
		`"auto_merge":false,"Auto_Merge":true`,
	} {
		t.Run(fields, func(t *testing.T) {
			t.Parallel()
			body := `{"fleet":"their-work","autopilot":true,` + fields + `}`
			p := newPeer(t, http.StatusAccepted, `{"from":"owner"}`)
			got := act(t, p.url, sent{method: launch.method, path: under(aID, launch.rest), body: body})
			if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("without the merge token: answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
			}
			got = act(t, p.url, sent{method: launch.method, path: under(aID, launch.rest), body: body, token: mergeToken})
			forwarded(t, p, got, route{http.MethodPost, "ships"}, "fleet_launch=1", body)
		})
	}
}

func TestALaunchInAFleetFromAStationIsRefused(t *testing.T) {
	t.Parallel()
	for _, path := range []string{fleetLaunch(bID), fleetLaunch(bID) + "/dirs"} {
		b := launched(t)
		bd := launchBoard(t, b, &links{})
		wantError(t, bd.send(t, http.MethodPost, path, `{"fleet":"w"}`, "X-Test-Station", aID), http.StatusForbidden)
		b.none(t)
		wantNoLocal(t, bd)
	}
}

// The order is on the station that launches it, which the crossing launch's read refuses.
func TestAnOrderLaunchInAnotherStationsFleetReadsItsDirs(t *testing.T) {
	t.Parallel()
	const body = `{"fleet":"their-work","harness":"claude","source":"gh","order_id":"o1"}`
	b := okStation(t)
	bd := newBoard(t, b)
	if rec := bd.send(t, http.MethodPost, fleetLaunch(bID)+"/dirs", body); rec.Code != http.StatusOK {
		t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
	got := calledWith(t, b)
	if got == nil || got.method != http.MethodPost || got.path != "/api/v1/launch-orders/dirs" || got.body != body {
		t.Errorf("the station got %+v, want the dirs read with the order", got)
	}
}

// Setting a switch is a file write, so it gets the short timeout; only the stops, which end ships one by one, are slow.
func TestAHoldFireSwitchOnAnotherStationUsesTheShortTimeout(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"hold-fire/on", "hold-fire/off", "fleets/w/hold-fire/on"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			bd := newBoard(t, okStation(t), func(r *relay.Relay) { r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce })
			wantError(t, bd.send(t, http.MethodPost, fleetPath(bID, path), ""), http.StatusGatewayTimeout)
		})
	}
}

func TestTheHoldFireStopAndCommodoreRoutesAreNotRelayedForAStationCaller(t *testing.T) {
	t.Parallel()
	for _, c := range []fleetCall{
		{http.MethodPost, "hold-fire/on", ""},
		{http.MethodPost, "hold-fire/off", ""},
		{http.MethodPost, "worker-ships/stop", ""},
		{http.MethodPost, "fleets/w/worker-ships/stop", ""},
		{http.MethodPost, "launch-orders/commodore", `{}`},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			wantError(t, bd.send(t, c.method, fleetPath(bID, c.path), c.body, "X-Test-Station", aID), http.StatusForbidden)
			b.none(t)
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestACampaignOrderAnswerAsLargeAsTheListIsRelayedAndAStationCannotSendIt(t *testing.T) {
	t.Parallel()
	t.Run("the whole list is answered", func(t *testing.T) {
		t.Parallel()
		body := jsonOf(4 << 20)
		bd := newBoard(t, newStation(t, answers(http.StatusOK, "application/json", body)))
		rec := bd.send(t, http.MethodPut, fleetPath(bID, "campaigns/order"), `{"ids":["a"]}`)
		if rec.Code != http.StatusOK || rec.Body.String() != body {
			t.Fatalf("answered %d with %d bytes, want the station's %d", rec.Code, rec.Body.Len(), len(body))
		}
	})
	t.Run("a station asking is refused and no one is called", func(t *testing.T) {
		t.Parallel()
		b := okStation(t)
		bd := newBoard(t, b)
		wantError(t, bd.send(t, http.MethodPut, fleetPath(bID, "campaigns/order"), `{"ids":["a"]}`, "X-Test-Station", aID), http.StatusForbidden)
		b.none(t)
		wantNoLocal(t, bd)
	})
}
