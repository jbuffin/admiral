package auth_test

// Pairing a station with one member of a group joins it to every member, over the fake tailnet in one process.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
)

const bobsLogin = "bob@example.com"

// code mints a pairing code on station k.
func (g *group) code(k string) string {
	g.t.Helper()
	rec := g.local(k, "POST", "/api/pairing-codes")
	var out struct{ Code string }
	if rec.Code/100 != 2 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Code == "" {
		g.t.Fatalf("mint a code on %s: %d %s", k, rec.Code, rec.Body)
	}
	return out.Code
}

// addStation is `admiral stations add` on station from, typing the code station k shows.
func (g *group) addStation(from, k, code string) *httptest.ResponseRecorder {
	g.t.Helper()
	body, err := json.Marshal(map[string]string{"name": "station-" + k, "code": code})
	if err != nil {
		g.t.Fatal(err)
	}
	return g.local(from, "POST", "/api/stations", string(body))
}

func (g *group) mustAdd(from, k string) {
	g.t.Helper()
	if rec := g.addStation(from, k, g.code(k)); rec.Code != http.StatusOK {
		g.t.Fatalf("%s adds %s: %d %s", from, k, rec.Code, rec.Body)
	}
}

// settle runs enough passes, each after the longest wait, for a change and the change it causes to arrive.
func (g *group) settle() {
	g.t.Helper()
	keys := make([]string, 0, len(g.members))
	for k := range g.members {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for range 4 {
		g.clk.advance(longestWait)
		for _, k := range keys {
			g.deliver(k)
		}
	}
}

// wantEveryPair has each station send each other one a change, which arrives only under a token the receiver takes.
func (g *group) wantEveryPair(when string, keys ...string) {
	g.t.Helper()
	ping := "ping " + when
	var sent [][2]string
	for _, from := range keys {
		for _, to := range keys {
			if from == to {
				continue
			}
			if err := g.auth(from).SendChange(g.members[to].id, testKind, ping); err != nil {
				g.t.Errorf("%s, %s has no station %s to call: %v", when, from, to, err)
				continue
			}
			sent = append(sent, [2]string{from, to})
		}
	}
	g.settle()
	for _, p := range sent {
		if !slices.Contains(g.applied(p[1]), p[0]+":"+ping) {
			g.t.Errorf("%s, a call from %s to %s never succeeded", when, p[0], p[1])
		}
	}
}

// listed is the stations station k lists besides itself, by key.
func (g *group) listed(k string) []string {
	g.t.Helper()
	rec := g.local(k, "GET", "/api/stations")
	var out struct {
		Self     struct{ ID string }
		Stations []struct{ ID string }
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Self.ID != g.members[k].id {
		g.t.Fatalf("GET /api/stations on %s: %d %s", k, rec.Code, rec.Body)
	}
	keys := []string{}
	for _, s := range out.Stations {
		keys = append(keys, g.keyOf(s.ID))
	}
	slices.Sort(keys)
	return keys
}

func (g *group) wantListed(k, when string, want ...string) {
	g.t.Helper()
	if got := g.listed(k); !slices.Equal(got, want) {
		g.t.Errorf("%s, station %s lists %v, want %v", when, k, got, want)
	}
}

// wantSameGroup checks that each station of the group lists all the others.
func (g *group) wantSameGroup(when string, on []string, group ...string) {
	g.t.Helper()
	for _, k := range on {
		g.wantListed(k, when, slices.DeleteFunc(slices.Clone(group), func(o string) bool { return o == k })...)
	}
}

func TestStationJoinPairsTheNewStationWithEveryMember(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.settle()
	all := []string{"a", "b", "c", "d"}
	g.wantSameGroup("after the join", all, all...)
	g.wantEveryPair("after the join", all...)
}

func TestStationJoinReachesAnOfflineMemberWhenItReturns(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.offline("b", true)
	g.mustAdd("a", "d")
	g.settle()
	all, up := []string{"a", "b", "c", "d"}, []string{"a", "c", "d"}
	g.wantSameGroup("with b offline", up, all...)
	g.wantEveryPair("with b offline", up...)

	// What is still to be sent outlives a restart of either station holding it.
	g.open("a")
	g.open("d")
	g.offline("b", false)
	g.settle()
	g.wantSameGroup("once b is back", all, all...)
	g.wantEveryPair("once b is back", all...)
}

func TestStationJoinCompletesWhenTheNewStationGoesOfflineRightAfterPairing(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.offline("d", true)
	g.settle()
	g.offline("d", false)
	g.settle()
	g.wantEveryPair("once d is back", "a", "b", "c", "d")
}

func TestStationJoinHoldsAChangeForAMemberWhoseTokenHasNotArrived(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.wantListed("d", "before any member has heard", "a", "b", "c")
	g.send("d", "b", "early")
	g.later("d")
	for _, r := range g.received("b") {
		if r.from == "d" {
			t.Errorf("d called b before b had given it a token: %s %s with %q", r.method, r.path, r.authorization)
		}
	}
	g.settle()
	g.wantApplied("b", "once the join completed", "d:early")
}

// The group here is one where c and d never paired, as two joins at once through different members leave it.
func TestStationJoinAgainInsideTheGroupKeepsEveryChange(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	for _, k := range []string{"a", "b"} {
		g.pair(k, "d")
		g.pair("d", k)
	}
	g.send("d", "b", "before")
	g.send("b", "d", "before")
	g.deliver("d")
	g.deliver("b")

	g.offline("b", true)
	g.mustAdd("a", "d")
	g.deliver("a")
	g.offline("b", false)
	// b is back and has not heard of the new pairing yet.
	g.send("d", "b", "window")
	g.later("d")
	g.wantApplied("b", "before b has heard of the new pairing", "d:before", "d:window")
	g.send("b", "d", "reply")
	g.deliver("b")
	g.settle()
	g.send("d", "b", "after")
	g.send("b", "d", "after")
	g.settle()
	g.wantApplied("b", "after the join", "d:before", "d:window", "d:after")
	g.wantApplied("d", "after the join", "b:before", "b:reply", "b:after")
	all := []string{"a", "b", "c", "d"}
	g.wantSameGroup("after the join", all, all...)
	g.wantEveryPair("after the join", all...)
}

// wantRefusedJoin checks a refusal saying every one of reasons.
func wantRefusedJoin(t *testing.T, rec *httptest.ResponseRecorder, reasons ...string) {
	t.Helper()
	if rec.Code < 400 || rec.Code > 499 {
		t.Fatalf("add: %d %s, want it refused", rec.Code, rec.Body)
	}
	got := errorText(t, rec)
	for _, r := range reasons {
		if !strings.Contains(strings.ToLower(got), strings.ToLower(r)) {
			t.Errorf("reason %q does not say %q", got, r)
		}
	}
}

func TestStationJoinRefusesAStationFromAnotherGroup(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(t *testing.T) *group
		extra string // the station d holds that a does not
		dHas  []string
		aHas  []string
		quiet bool // nothing is queued, so a pass can only deliver what the refused add left behind
	}{
		"d holds a stranger to the group": {func(t *testing.T) *group {
			g := newGroup(t, "a", "b")
			g.join("d", alice)
			g.join("e", alice)
			g.pair("d", "e")
			return g
		}, "e", []string{"e"}, []string{"b"}, true},
		"d holds a member's id from another node": {func(t *testing.T) *group {
			g := newGroup(t, "a", "b")
			g.join("d", alice)
			other := g.members["b"].node
			other.StableID = "nElsewhere"
			if err := g.auth("d").AddStation(auth.NewStation{Station: station.Identity{ID: g.members["b"].id, Name: "Station b"},
				Node: other, Token: "fake-token-held", PeerToken: "fake-token-peer"}); err != nil {
				t.Fatal(err)
			}
			return g
		}, "b", []string{"b"}, []string{"b"}, true},
		"d holds a station a has removed": {func(t *testing.T) *group {
			g := newGroup(t, "a", "b", "c", "d")
			if rec := g.local("a", "DELETE", "/api/stations/"+g.members["c"].id); rec.Code != http.StatusNoContent {
				t.Fatalf("remove c: %d %s", rec.Code, rec.Body)
			}
			return g
			// A removal that spreads would take c from d on a pass, so none is run.
		}, "c", []string{"a", "b", "c"}, []string{"b", "d"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := c.setup(t)
			code := g.code("d")
			wantRefusedJoin(t, g.addStation("a", "d", code), "another group", "leave")
			if c.quiet {
				// No clock advance, which would expire the code; anything newly queued is due at once.
				for _, k := range []string{"a", "d", "a", "d"} {
					g.deliver(k)
				}
			}
			g.wantListed("a", "after the refusal", c.aHas...)
			g.wantListed("d", "after the refusal", c.dHas...)

			if rec := g.local("d", "DELETE", "/api/stations/"+g.members[c.extra].id); rec.Code != http.StatusNoContent {
				t.Fatalf("remove %s from d: %d %s", c.extra, rec.Code, rec.Body)
			}
			if rec := g.addStation("a", "d", code); rec.Code != http.StatusOK {
				t.Errorf("the same code once d has left: %d %s, want it still usable", rec.Code, rec.Body)
			}
		})
	}
}

// joiner starts station d on the tailnet, paired with nothing, under name.
func (g *group) joiner(name string) {
	g.t.Helper()
	g.join("d", alice)
	writeIdentity(g.t, g.members["d"].home, `{"id":"`+g.members["d"].id+`","name":"Station d"}`)
	g.mustRename("d", "d", name)
}

func (g *group) mustRename(on, target, name string) {
	g.t.Helper()
	if rec := g.rename(on, target, name); rec.Code != http.StatusOK {
		g.t.Fatalf("%s renames %s to %q: %d %s", on, target, name, rec.Code, rec.Body)
	}
}

func TestStationJoinRefusesATakenNameAndKeepsTheCode(t *testing.T) {
	for name, c := range map[string]struct {
		joinerName string
		// unnamed leaves the joining station's own check as the only one.
		unnamed bool
		status  int
	}{
		"the adding station refuses":                     {"STATION B", false, http.StatusBadRequest},
		"the joining station refuses the sponsor's name": {"Station a", true, http.StatusConflict},
		"the joining station refuses a member's name":    {"STATION B", true, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			g := namedGroup(t)
			g.joiner(c.joinerName)
			g.set("d", func(m *member) { m.unnamed = c.unnamed })
			code := g.code("d")
			rec := g.addStation("a", "d", code)
			if rec.Code != c.status {
				t.Fatalf("add: %d %s, want %d", rec.Code, rec.Body, c.status)
			}
			wantRefusedJoin(t, rec, "another station is already named "+c.joinerName+"; rename one of them first")
			g.wantListed("a", "after the refusal", "b", "c")
			g.wantListed("d", "after the refusal", []string{}...)

			g.mustRename("d", "d", "Studio")
			if rec := g.addStation("a", "d", code); rec.Code != http.StatusOK {
				t.Errorf("the same code after a rename: %d %s, want it still usable", rec.Code, rec.Body)
			}
		})
	}
}

// A station the sponsor already holds is in the group, whatever it is called now.
func TestStationJoinAddsAHeldStationWhoseNameIsTaken(t *testing.T) {
	for name, held := range map[string]func(g *group){
		"both hold each other":  func(g *group) { g.pair("a", "d"); g.pair("d", "a") },
		"only the sponsor does": func(g *group) { g.pair("a", "d") },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, "a")
			writeIdentity(t, g.members["a"].home, `{"id":"`+g.members["a"].id+`","name":"Station a"}`)
			g.joiner("Station a")
			held(g)
			g.mustAdd("a", "d")
		})
	}
}

// The login rule waits on an engineer decision, so it stands alone.
func TestStationJoinRefusesAMemberLoginTheNewStationDoesNotAllow(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.join("c", bobsLogin)
	for _, k := range []string{"a", "b", "c"} {
		g.set(k, func(m *member) { m.allows = []string{alice, bobsLogin} })
	}
	for _, k := range []string{"a", "b"} {
		g.pair(k, "c")
		g.pair("c", k)
	}
	g.join("d", alice)
	code := g.code("d")
	wantRefusedJoin(t, g.addStation("a", "d", code), "Station c", "login")
	g.wantListed("d", "after the refusal", []string{}...)
	g.wantListed("a", "after the refusal", "b", "c")

	g.set("d", func(m *member) { m.allows = []string{alice, bobsLogin} })
	if rec := g.addStation("a", "d", code); rec.Code != http.StatusOK {
		t.Errorf("the same code once d allows %s: %d %s", bobsLogin, rec.Code, rec.Body)
	}
}
