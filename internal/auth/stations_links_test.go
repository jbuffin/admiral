// Linked fleets: made, changed and removed through the HTTP API, and the same on every station.
package auth_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type fleetRef struct {
	Station string `json:"station"`
	Fleet   string `json:"fleet"`
}

type linkView struct {
	ID     string     `json:"id"`
	Fleets []fleetRef `json:"fleets"`
}

const linksPath = "/api/stations/links"

func ref(k, fleet string) fleetRef { return fleetRef{strings.Repeat(k, 32), fleet} }

func linkBody(t *testing.T, fleets []fleetRef) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"fleets": fleets})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// parseLinks reads a listing's links, in an order that does not depend on the server's.
func parseLinks(t *testing.T, rec *httptest.ResponseRecorder) []linkView {
	t.Helper()
	var l struct{ Links *[]linkView }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &l) != nil || l.Links == nil {
		t.Fatalf("GET /api/stations has no list of links: %d %s", rec.Code, rec.Body)
	}
	out := *l.Links
	for _, link := range out {
		slices.SortFunc(link.Fleets, func(a, b fleetRef) int { return strings.Compare(a.Station+a.Fleet, b.Station+b.Fleet) })
	}
	slices.SortFunc(out, func(a, b linkView) int {
		x, _ := json.Marshal(a.Fleets)
		y, _ := json.Marshal(b.Fleets)
		return strings.Compare(string(x), string(y))
	})
	return out
}

func (g *group) links(k string) []linkView {
	g.t.Helper()
	return parseLinks(g.t, g.local(k, "GET", "/api/stations"))
}

// fleetSets is the links of station k without their ids.
func (g *group) fleetSets(k string) [][]fleetRef {
	g.t.Helper()
	out := [][]fleetRef{}
	for _, l := range g.links(k) {
		out = append(out, l.Fleets)
	}
	return out
}

func (g *group) wantLinks(when string, on []string, want ...[]fleetRef) {
	g.t.Helper()
	if want == nil {
		want = [][]fleetRef{}
	}
	for _, k := range on {
		if got := g.fleetSets(k); !slices.EqualFunc(got, want, slices.Equal[[]fleetRef]) {
			g.t.Errorf("%s, station %s lists links %v, want %v", when, k, got, want)
		}
	}
}

// link makes a link on station k and returns its id.
func (g *group) link(k string, fleets ...fleetRef) string {
	g.t.Helper()
	if rec := g.local(k, "POST", linksPath, linkBody(g.t, fleets)); rec.Code/100 != 2 {
		g.t.Fatalf("link %v on %s: %d %s", fleets, k, rec.Code, rec.Body)
	}
	for _, l := range g.links(k) {
		if slices.Contains(l.Fleets, fleets[0]) && l.ID != "" {
			return l.ID
		}
	}
	g.t.Fatalf("%s does not list the link of %v it made: %v", k, fleets, g.links(k))
	return ""
}

func (g *group) changeLink(k, id string, fleets ...fleetRef) {
	g.t.Helper()
	if rec := g.local(k, "PATCH", linksPath+"/"+id, linkBody(g.t, fleets)); rec.Code/100 != 2 {
		g.t.Fatalf("change link on %s to %v: %d %s", k, fleets, rec.Code, rec.Body)
	}
}

func (g *group) unlink(k, id string) {
	g.t.Helper()
	if rec := g.local(k, "DELETE", linksPath+"/"+id); rec.Code/100 != 2 {
		g.t.Fatalf("unlink on %s: %d %s", k, rec.Code, rec.Body)
	}
}

var everyone = []string{"a", "b", "c"}

func wantRefused(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	// An unrouted request answers 404 or 405 as plain text, so the reason is checked too.
	if rec.Code != status {
		t.Errorf("answered %d %s, want %d", rec.Code, rec.Body, status)
		return
	}
	if errorText(t, rec) == "" {
		t.Errorf("answered %d %s, want a reason", rec.Code, rec.Body)
	}
}

func TestLinkMadeOnOneStationShowsOnEveryMember(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	want := []fleetRef{ref("a", "work"), ref("b", "work")}
	g.wantLinks("where it was made", []string{"a"}, want)
	g.deliver("a")
	g.wantLinks("after one pass", everyone, want)
	for _, k := range everyone {
		g.open(k)
		if got := g.links(k); len(got) != 1 || got[0].ID != id {
			t.Errorf("after a restart %s lists %v, want the one link %s", k, got, id)
		}
	}
}

func TestLinkChangedOnAnotherStationShowsOnEveryMember(t *testing.T) {
	g := namedGroup(t)
	id := g.link("c", ref("a", "work"), ref("b", "work"))
	g.deliver("c")
	g.changeLink("a", id, ref("a", "home"), ref("b", "work"), ref("c", "work"))
	g.deliver("a")
	g.wantLinks("after the change", everyone, []fleetRef{ref("a", "home"), ref("b", "work"), ref("c", "work")})
	for _, k := range everyone {
		if got := g.links(k); len(got) != 1 || got[0].ID != id {
			t.Errorf("%s lists %v, want the link to keep id %s", k, got, id)
		}
	}
}

func TestUnlinkingOnOneStationRemovesTheLinkEverywhere(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	g.link("a", ref("a", "home"), ref("b", "home"))
	g.deliver("a")
	g.unlink("c", id)
	g.deliver("c")
	g.wantLinks("after unlinking", everyone, []fleetRef{ref("a", "home"), ref("b", "home")})
}

func TestLinkRefusesWhatItCannotHold(t *testing.T) {
	cases := map[string]struct {
		status int
		fleets []fleetRef
	}{
		"two fleets of one station":       {400, []fleetRef{ref("c", "work"), ref("c", "home")}},
		"one fleet twice":                 {400, []fleetRef{ref("c", "home"), ref("c", "home")}},
		"a fleet already in another link": {409, []fleetRef{ref("a", "work"), ref("c", "home")}},
		"only one fleet":                  {400, []fleetRef{ref("c", "home")}},
		"no fleets":                       {400, []fleetRef{}},
		"a station nobody paired":         {404, []fleetRef{ref("c", "home"), ref("d", "home")}},
		"a fleet this station lacks":      {404, []fleetRef{ref("a", "games"), ref("c", "home")}},
	}
	first := []fleetRef{ref("a", "work"), ref("b", "work")}
	second := []fleetRef{ref("a", "home"), ref("b", "home")}
	// A second link shows that a station may be in several, and gives PATCH something to clash.
	setup := func(t *testing.T) (*group, string) {
		g := namedGroup(t)
		g.link("a", first...)
		id := g.link("a", second...)
		g.deliver("a")
		return g, id
	}
	for name, c := range cases {
		for _, method := range []string{"POST", "PATCH"} {
			t.Run(method+" "+name, func(t *testing.T) {
				g, id := setup(t)
				before := len(g.changesTo("b"))
				target := linksPath
				if method == "PATCH" {
					target += "/" + id
				}
				wantRefused(t, g.local("a", method, target, linkBody(t, c.fleets)), c.status)
				g.deliver("a")
				g.wantLinks("after a refusal", everyone, second, first)
				if got := len(g.changesTo("b")); got != before {
					t.Errorf("a refused link sent b %d changes", got-before)
				}
			})
		}
	}
}

func TestChangingAnUnknownLinkIsNotFound(t *testing.T) {
	g := namedGroup(t)
	body := linkBody(t, []fleetRef{ref("a", "work"), ref("b", "work")})
	wantRefused(t, g.local("a", "PATCH", linksPath+"/nosuchlink", body), http.StatusNotFound)
	wantRefused(t, g.local("a", "DELETE", linksPath+"/nosuchlink"), http.StatusNotFound)
	g.wantLinks("after both", []string{"a"})
}

func TestLinkRefusesAFleetAnotherStationSaidItLacks(t *testing.T) {
	p := newStatusRig(t)
	link := func(fleet string) *httptest.ResponseRecorder {
		body := linkBody(t, []fleetRef{{stationAID, "home"}, {stationBID, fleet}})
		return p.do(req{method: "POST", target: linksPath, body: body, remote: loopback, host: "127.0.0.1:7420",
			hdr: map[string]string{"Content-Type": "application/json"}})
	}
	listed := func() []linkView {
		return parseLinks(t, p.do(req{method: "GET", target: "/api/stations", remote: loopback, host: "127.0.0.1:7420"}))
	}
	p.list() // B answers that its one fleet is "work".
	wantRefused(t, link("games"), http.StatusNotFound)
	if got := listed(); len(got) != 0 {
		t.Errorf("a refused link was saved: %v", got)
	}
	if rec := link("work"); rec.Code/100 != 2 {
		t.Errorf("linking a fleet B reported: %d %s", rec.Code, rec.Body)
	}
	if got := listed(); len(got) != 1 {
		t.Errorf("links %v, want the one with B's reported fleet", got)
	}
}

func TestLinkAcceptsAFleetOfAStationWhoseFleetsWereNeverRead(t *testing.T) {
	g := namedGroup(t)
	g.link("a", ref("a", "work"), ref("b", "games"))
	g.wantLinks("after linking", []string{"a"}, []fleetRef{ref("a", "work"), ref("b", "games")})
}

func TestOnlyAPersonsCallerMayLink(t *testing.T) {
	p := newStatusRig(t)
	call := func(r req, method, target, body string) *httptest.ResponseRecorder {
		r.method, r.target, r.body = method, target, body
		if r.hdr == nil {
			r.hdr = map[string]string{}
		}
		r.hdr["Content-Type"] = "application/json"
		return p.do(r)
	}
	local := req{remote: loopback, host: "127.0.0.1:7420"}
	asStation := func() req {
		r := tailReq(alice)
		r.hdr["Authorization"] = "Bearer " + fakeTokenMintedForB
		return r
	}
	body := linkBody(t, []fleetRef{{stationAID, "home"}, {stationBID, "work"}})
	listed := func() []linkView { return parseLinks(t, call(local, "GET", "/api/stations", "")) }

	wantRefused(t, call(asStation(), "POST", linksPath, body), http.StatusForbidden)
	if got := listed(); len(got) != 0 {
		t.Errorf("a station's POST made %v", got)
	}
	device := p.pairLAN()
	if rec := call(lanReq(bearer(device)), "POST", linksPath, body); rec.Code/100 != 2 {
		t.Fatalf("a paired device linking: %d %s", rec.Code, rec.Body)
	}
	made := listed()
	if len(made) != 1 {
		t.Fatalf("links %v, want one", made)
	}
	wantRefused(t, call(asStation(), "PATCH", linksPath+"/"+made[0].ID, body), http.StatusForbidden)
	wantRefused(t, call(asStation(), "DELETE", linksPath+"/"+made[0].ID, ""), http.StatusForbidden)
	if got := listed(); len(got) != 1 {
		t.Errorf("after a station's PATCH and DELETE, links %v, want the one", got)
	}
}

func TestLinksEditedAtOnceEndTheSameOnEveryMember(t *testing.T) {
	onA := []fleetRef{ref("a", "work"), ref("c", "work")}
	onB := []fleetRef{ref("b", "work"), ref("c", "work")}

	t.Run("equal versions, the higher station id wins", func(t *testing.T) {
		g := namedGroup(t)
		g.link("a", onA...)
		g.link("b", onB...)
		g.settle()
		g.wantLinks("once settled", everyone, onB)
	})
	t.Run("the higher version wins over the higher station id", func(t *testing.T) {
		g := namedGroup(t)
		id := g.link("a", ref("a", "home"), ref("c", "home"))
		g.changeLink("a", id, onA...)
		g.link("b", onB...)
		g.settle()
		g.wantLinks("once settled", everyone, onA)
	})
	t.Run("an edit made after receiving a set replaces it", func(t *testing.T) {
		g := namedGroup(t)
		id := g.link("c", onB...)
		g.changeLink("c", id, ref("b", "home"), ref("c", "home"))
		g.settle()
		g.changeLink("a", id, onA...)
		g.settle()
		g.wantLinks("once settled", everyone, onA)
	})
}

// linkChange is the kind and payload of the newest change station k was sent.
func (g *group) linkChange(k string) (string, map[string]any) {
	g.t.Helper()
	got := g.changesTo(k)
	if len(got) == 0 {
		g.t.Fatalf("%s was sent no change", k)
	}
	var c struct {
		Kind    string
		Payload map[string]any
	}
	if err := json.Unmarshal([]byte(got[len(got)-1].body), &c); err != nil {
		g.t.Fatalf("change to %s: %v", k, err)
	}
	return c.Kind, c.Payload
}

// redeliver has a send b a change by hand and checks b took it off a's queue.
func (g *group) redeliver(kind string, payload any) {
	g.t.Helper()
	before := len(g.changesTo("b"))
	if err := g.auth("a").SendChange(g.members["b"].id, kind, payload); err != nil {
		g.t.Fatalf("SendChange: %v", err)
	}
	g.later("a")
	got := g.changesTo("b")
	if len(got) != before+1 || got[before].status != http.StatusNoContent {
		g.t.Fatalf("b answered %+v, want one more 204 so the sender's queue moves on", got[before:])
	}
}

func TestLinkSetReceivedAgainOrLateChangesNothing(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	g.deliver("a")
	kind, old := g.linkChange("b")
	newer := []fleetRef{ref("a", "home"), ref("b", "home")}
	g.changeLink("a", id, newer...)
	g.later("a")
	_, current := g.linkChange("b")
	g.redeliver(kind, current)
	g.wantLinks("after the same set again", []string{"b"}, newer)
	g.redeliver(kind, old)
	g.wantLinks("after an older set", []string{"b"}, newer)
}

// edited is a copy of a received set with every number raised, so that it counts as newer, and its first link edited.
func edited(t *testing.T, payload map[string]any, edit func(links []any, link map[string]any) []any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for key, v := range out {
		switch v := v.(type) {
		case float64:
			out[key] = v + 100
		case []any:
			if len(v) == 0 {
				continue
			}
			if link, ok := v[0].(map[string]any); ok && link["fleets"] != nil {
				out[key], found = edit(v, link), true
			}
		}
	}
	if !found {
		t.Fatalf("the change carries no list of links: %s", raw)
	}
	return out
}

func addFleet(k, fleet string) func([]any, map[string]any) []any {
	return func(links []any, link map[string]any) []any {
		link["fleets"] = append(link["fleets"].([]any), map[string]any{"station": strings.Repeat(k, 32), "fleet": fleet})
		return links
	}
}

func TestReceivedLinkSet(t *testing.T) {
	base := []fleetRef{ref("a", "work"), ref("b", "work")}
	sent := func(t *testing.T) (*group, string, map[string]any) {
		g := namedGroup(t)
		g.link("a", base...)
		g.deliver("a")
		kind, payload := g.linkChange("b")
		return g, kind, payload
	}
	// The member that added station d may not have reached this one yet.
	t.Run("keeps the fleet of a station it does not know", func(t *testing.T) {
		g, kind, payload := sent(t)
		g.redeliver(kind, edited(t, payload, addFleet("d", "work")))
		g.wantLinks("after a newer set", []string{"b"}, append(slices.Clone(base), ref("d", "work")))
	})
	dropped := map[string]func([]any, map[string]any) []any{
		"two fleets of one station": addFleet("a", "home"),
		"a link of one fleet": func(links []any, link map[string]any) []any {
			link["fleets"] = link["fleets"].([]any)[:1]
			return links
		},
		"a fleet in two links": func(links []any, link map[string]any) []any {
			return append(links, map[string]any{"id": "another", "fleets": link["fleets"]})
		},
	}
	for name, edit := range dropped {
		t.Run("drops one with "+name, func(t *testing.T) {
			g, kind, payload := sent(t)
			g.redeliver(kind, edited(t, payload, edit))
			g.wantLinks("after a set that breaks the rules", []string{"b"}, base)
		})
	}
	// An edit of it would wrap to version 0, which no member takes.
	t.Run("drops one with the highest version", func(t *testing.T) {
		g, kind, payload := sent(t)
		top := edited(t, payload, addFleet("d", "work"))
		top["version"] = uint64(math.MaxUint64)
		g.redeliver(kind, top)
		g.wantLinks("after the highest version", []string{"b"}, base)
	})
	t.Run("drops what is not a set", func(t *testing.T) {
		g, kind, _ := sent(t)
		g.redeliver(kind, 5)
		g.wantLinks("after a payload it cannot read", []string{"b"}, base)
	})
}

func TestStationAddedLaterGetsTheGroupsLinks(t *testing.T) {
	g := namedGroup(t)
	g.link("a", ref("a", "work"), ref("b", "work"))
	g.settle()
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.settle()
	g.wantLinks("after joining", []string{"a", "b", "c", "d"}, []fleetRef{ref("a", "work"), ref("b", "work")})
}

// A station that left a group keeps its links, with a version that may be higher than the new group's.
func TestStationAddedWithOldLinksTakesTheGroups(t *testing.T) {
	for name, groupHasLinks := range map[string]bool{"a group with a link": true, "a group with none": false} {
		t.Run(name, func(t *testing.T) {
			g := namedGroup(t)
			g.join("d", alice)
			g.join("e", alice)
			g.pair("d", "e")
			g.pair("e", "d")
			id := g.link("d", ref("d", "work"), ref("e", "work"))
			for _, fleet := range []string{"home", "work", "home"} {
				g.changeLink("d", id, ref("d", fleet), ref("e", fleet))
			}
			g.settle()
			if rec := g.local("d", "DELETE", "/api/stations/"+g.members["e"].id); rec.Code != http.StatusNoContent {
				t.Fatalf("d leaves e: %d %s", rec.Code, rec.Body)
			}
			var want [][]fleetRef
			if groupHasLinks {
				g.link("a", ref("a", "work"), ref("b", "work"))
				g.settle()
				want = append(want, []fleetRef{ref("a", "work"), ref("b", "work")})
			}
			g.mustAdd("a", "d")
			g.settle()
			group := []string{"a", "b", "c", "d"}
			g.wantLinks("after joining", group, want...)

			// A joiner that kept its own higher version would drop the group's next edit.
			g.link("a", ref("a", "home"), ref("c", "home"))
			g.settle()
			want = append([][]fleetRef{{ref("a", "home"), ref("c", "home")}}, want...)
			g.wantLinks("after the group's next edit", group, want...)
		})
	}
}

func TestStationAddedAgainKeepsItsNewerLinks(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	g.settle()
	newer := []fleetRef{ref("a", "home"), ref("b", "home")}
	g.changeLink("b", id, newer...) // a has not received it.
	g.mustAdd("a", "b")
	g.deliver("a")
	g.wantLinks("after a added it again with an older set", []string{"b"}, newer)
}
