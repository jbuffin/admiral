// Renaming a station from any member of its group.
package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/station"
)

const nameChange = "station-name"

func writeIdentity(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "station.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// namedGroup is a group whose members each have the station.json a real Admiral creates at start.
func namedGroup(t *testing.T) *group {
	t.Helper()
	g := newGroup(t, "a", "b", "c")
	for k, m := range g.members {
		writeIdentity(t, m.home, `{"id":"`+m.id+`","name":"Station `+k+`"}`)
	}
	return g
}

// names is what station k lists: its own name under "self", each other station's under its key.
func (g *group) names(k string) map[string]string {
	g.t.Helper()
	rec := g.local(k, "GET", "/api/stations")
	var l stationList
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &l) != nil {
		g.t.Fatalf("GET /api/stations on %s: %d %s", k, rec.Code, rec.Body)
	}
	out := map[string]string{"self": l.Self.Name}
	for _, s := range l.Stations {
		out[g.keyOf(s.ID)] = s.Name
	}
	return out
}

func (g *group) rename(on, target, name string) *httptest.ResponseRecorder {
	g.t.Helper()
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		g.t.Fatal(err)
	}
	return g.local(on, "PATCH", "/api/stations/"+g.members[target].id, string(body))
}

// savedName is the name station k would load at its next start.
func (g *group) savedName(k string) string {
	g.t.Helper()
	ident, err := station.Load(g.members[k].home, station.Lookup{})
	if err != nil || ident.ID != g.members[k].id {
		g.t.Fatalf("load %s's identity: %+v %v", k, ident, err)
	}
	return ident.Name
}

// changesTo is the changes station k has been sent.
func (g *group) changesTo(k string) []request {
	var out []request
	for _, r := range g.received(k) {
		if strings.HasSuffix(r.path, "/stations/changes") {
			out = append(out, r)
		}
	}
	return out
}

func wantRenamed(t *testing.T, rec *httptest.ResponseRecorder, id, name string) {
	t.Helper()
	var out struct{ ID, Name string }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.ID != id || out.Name != name {
		t.Errorf("rename: %d %s, want 200 with id %s and name %q", rec.Code, rec.Body, id, name)
	}
}

func wantName(t *testing.T, g *group, on, of, want string) {
	t.Helper()
	key := of
	if on == of {
		key = "self"
	}
	if got := g.names(on)[key]; got != want {
		t.Errorf("%s lists %s as %q, want %q", on, of, got, want)
	}
}

func TestRenamingAnotherStationShowsOnEveryMember(t *testing.T) {
	g := namedGroup(t)
	wantRenamed(t, g.rename("a", "c", "  Studio  "), g.members["c"].id, "Studio")
	wantName(t, g, "a", "c", "Studio")
	g.deliver("a")
	wantName(t, g, "b", "c", "Studio")
	wantName(t, g, "c", "c", "Studio")
	if got := g.savedName("c"); got != "Studio" {
		t.Errorf("c's station.json names it %q, want Studio", got)
	}
	g.open("b")
	wantName(t, g, "b", "c", "Studio")
}

func TestRenamingThisStationShowsOnEveryMember(t *testing.T) {
	g := namedGroup(t)
	wantRenamed(t, g.rename("a", "a", "Studio"), g.members["a"].id, "Studio")
	wantName(t, g, "a", "a", "Studio")
	if got := g.savedName("a"); got != "Studio" {
		t.Errorf("a's station.json names it %q, want Studio", got)
	}
	g.deliver("a")
	wantName(t, g, "b", "a", "Studio")
	wantName(t, g, "c", "a", "Studio")
	// The same name again is no clash with itself.
	wantRenamed(t, g.rename("a", "a", "Studio"), g.members["a"].id, "Studio")
}

func TestRenameRefusesWhatItCannotUse(t *testing.T) {
	cases := []struct {
		name, target, newName string
		status                int
	}{
		{"another station's name", "c", "Station b", http.StatusConflict},
		{"another station's name in other case", "c", "STATION B", http.StatusConflict},
		{"this station's name for another", "c", "station A", http.StatusConflict},
		{"another station's name for this one", "a", "station B", http.StatusConflict},
		{"another's name plus a zero-width space", "c", "Station b​", http.StatusConflict},
		{"another's name behind a bidi override", "c", "‮Station b", http.StatusConflict},
		{"another's name after a hidden space", "c", "​ Station b", http.StatusConflict},
		{"another's name with a control character", "c", "Station\x00 b", http.StatusConflict},
		{"only invisible characters", "c", "​​", http.StatusBadRequest},
		{"only spaces", "c", "   ", http.StatusBadRequest},
		{"empty", "a", "", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := namedGroup(t)
			rec := g.rename("a", c.target, c.newName)
			if rec.Code != c.status || errorText(t, rec) == "" {
				t.Errorf("rename %s to %q: %d %s, want %d with a reason", c.target, c.newName, rec.Code, rec.Body, c.status)
			}
			wantName(t, g, "a", c.target, "Station "+c.target)
			g.deliver("a")
			for _, k := range []string{"b", "c"} {
				if got := g.changesTo(k); len(got) != 0 {
					t.Errorf("a refused rename sent %s %+v", k, got)
				}
			}
		})
	}
}

func TestRenamingAnUnknownStationIsNotFound(t *testing.T) {
	g := namedGroup(t)
	rec := g.local("a", "PATCH", "/api/stations/"+strings.Repeat("d", 32), `{"name":"Studio"}`)
	if rec.Code != http.StatusNotFound || errorText(t, rec) == "" {
		t.Errorf("rename an unknown station: %d %s, want 404 with a reason", rec.Code, rec.Body)
	}
}

func TestRenameThatCannotSaveIsNotSpread(t *testing.T) {
	g := namedGroup(t)
	writeIdentity(t, g.members["a"].home, `{"id":`)
	if rec := g.rename("a", "a", "Studio"); rec.Code < 500 {
		t.Errorf("rename with a damaged station.json: %d %s, want a server error", rec.Code, rec.Body)
	}
	wantName(t, g, "a", "a", "Station a")
	g.deliver("a")
	if got := g.changesTo("b"); len(got) != 0 {
		t.Errorf("an unsaved rename was spread: %+v", got)
	}
}

func TestReceivedRenameThatCannotSaveIsSentAgain(t *testing.T) {
	g := namedGroup(t)
	writeIdentity(t, g.members["c"].home, `{"id":`)
	wantRenamed(t, g.rename("a", "c", "Studio"), g.members["c"].id, "Studio")
	g.deliver("a")
	if got := g.changesTo("c"); len(got) != 1 || got[0].status != http.StatusInternalServerError {
		t.Fatalf("c, unable to save, answered %+v, want one 500", got)
	}
	wantName(t, g, "c", "c", "Station c")
	writeIdentity(t, g.members["c"].home, `{"id":"`+g.members["c"].id+`"}`)
	g.later("a")
	wantName(t, g, "c", "c", "Studio")
}

func TestUnusableReceivedRenameIsDropped(t *testing.T) {
	cases := map[string]string{
		"not an object":      `5`,
		"an unheld station":  `{"id":"` + strings.Repeat("d", 32) + `","name":"Studio"}`,
		"a name of spaces":   `{"id":"` + strings.Repeat("c", 32) + `","name":"   "}`,
		"no name for itself": `{"id":"` + strings.Repeat("b", 32) + `"}`,
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			g := namedGroup(t)
			before := g.names("b")
			if err := g.auth("a").SendChange(g.members["b"].id, nameChange, json.RawMessage(payload)); err != nil {
				t.Fatalf("SendChange: %v", err)
			}
			g.deliver("a")
			if got := g.changesTo("b"); len(got) != 1 || got[0].status != http.StatusNoContent {
				t.Errorf("b answered %+v, want one 204 so the sender's queue moves on", got)
			}
			after := g.names("b")
			for k, was := range before {
				if after[k] != was {
					t.Errorf("b now lists %s as %q, was %q", k, after[k], was)
				}
			}
			if len(after) != len(before) || g.savedName("b") != "Station b" {
				t.Errorf("b changed: %v, saved name %q", after, g.savedName("b"))
			}
		})
	}
}

// Uniqueness is checked where the rename is made, not where it arrives.
func TestReceivedRenameIsAppliedEvenWhenTheNameIsTaken(t *testing.T) {
	g := namedGroup(t)
	err := g.auth("a").SendChange(g.members["b"].id, nameChange, map[string]string{"id": g.members["c"].id, "name": "Station a"})
	if err != nil {
		t.Fatalf("SendChange: %v", err)
	}
	g.deliver("a")
	wantName(t, g, "b", "c", "Station a")
}

func TestAGroupThatAlreadyHasTwoOfOneNameLoadsAndCanRenameOneOut(t *testing.T) {
	g := namedGroup(t)
	if err := g.auth("a").SendChange(g.members["b"].id, nameChange, map[string]string{"id": g.members["c"].id, "name": "Station a"}); err != nil {
		t.Fatalf("SendChange: %v", err)
	}
	g.deliver("a")
	g.open("b")
	wantName(t, g, "b", "a", "Station a")
	wantName(t, g, "b", "c", "Station a")
	wantRenamed(t, g.rename("b", "c", "Shed"), g.members["c"].id, "Shed")
	wantName(t, g, "b", "c", "Shed")
}

// Bites under -race: readers of this station's identity run while renames replace it.
func TestRenamingThisStationWhileItIsRead(t *testing.T) {
	g := namedGroup(t)
	wantRenamed(t, g.rename("b", "a", "From b"), g.members["a"].id, "From b")
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		g.deliver("b")
	}()
	go func() {
		defer wg.Done()
		for range 10 {
			if rec := g.rename("a", "a", "Studio"); rec.Code != 200 {
				t.Errorf("rename: %d %s", rec.Code, rec.Body)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 10 {
			if rec := g.local("a", "GET", "/api/stations"); rec.Code != 200 {
				t.Errorf("list: %d %s", rec.Code, rec.Body)
				return
			}
		}
	}()
	wg.Wait()
	// Concurrent renames may leave either name; one after them settles it.
	wantRenamed(t, g.rename("a", "a", "Final"), g.members["a"].id, "Final")
	if got, saved := g.names("a")["self"], g.savedName("a"); got != "Final" || saved != "Final" {
		t.Errorf("a lists itself as %q and saved %q, want Final", got, saved)
	}
}

func TestOnlyAPersonsCallerMayRename(t *testing.T) {
	p := newStatusRig(t)
	device := p.pairLAN()
	patch := func(r req, name string) *httptest.ResponseRecorder {
		r.method, r.target, r.body = "PATCH", "/api/stations/"+stationBID, `{"name":"`+name+`"}`
		if r.hdr == nil {
			r.hdr = map[string]string{}
		}
		r.hdr["Content-Type"] = "application/json"
		return p.do(r)
	}
	wantRenamed(t, patch(req{remote: loopback, host: "127.0.0.1:7420"}, "Local"), stationBID, "Local")
	wantRenamed(t, patch(lanReq(bearer(device)), "Device"), stationBID, "Device")
	cookie := map[string]string{"Cookie": cookieKey + "=" + device, "Origin": "http://192.168.1.10:7420"}
	wantRenamed(t, patch(lanReq(cookie), "Cookie"), stationBID, "Cookie")

	station := tailReq(alice)
	station.hdr["Authorization"] = "Bearer " + fakeTokenMintedForB
	if rec := patch(station, "Peer"); rec.Code != http.StatusForbidden || errorText(t, rec) == "" {
		t.Errorf("a station renaming directly: %d %s, want 403 with a reason", rec.Code, rec.Body)
	}
	if l := p.list(); l.Stations[0].Name != "Cookie" {
		t.Errorf("listed as %q, want Cookie", l.Stations[0].Name)
	}
}

// listedName is station of's name as station on's listener would read it.
func (g *group) listedName(on, of string) string {
	a := g.auth(on)
	if on == of {
		return a.Self().Name
	}
	for _, s := range a.PairedStations() {
		if s.ID == g.members[of].id {
			return s.Name
		}
	}
	return ""
}

func TestARenameTellsWhatListensForStationChanges(t *testing.T) {
	for name, c := range map[string]struct{ on, target, listener string }{
		"another station, where it is made": {"a", "c", "a"},
		"this station, where it is made":    {"a", "a", "a"},
		"another station, received":         {"a", "c", "b"},
		"its own name, received":            {"a", "c", "c"},
	} {
		t.Run(name, func(t *testing.T) {
			g := namedGroup(t)
			var mu sync.Mutex
			var seen []string
			g.auth(c.listener).OnStationsChanged(func() {
				got := g.listedName(c.listener, c.target)
				mu.Lock()
				defer mu.Unlock()
				seen = append(seen, got)
			})
			g.mustRename(c.on, c.target, "Studio")
			g.deliver(c.on)
			mu.Lock()
			defer mu.Unlock()
			if !slices.Contains(seen, "Studio") {
				t.Errorf("%s's listener read %q, want it told once %s is Studio", c.listener, seen, c.target)
			}
		})
	}
}

// A dashboard reloads the list on this signal, and reading the list must not raise it again.
func TestListingTheStationsIsNoStationChange(t *testing.T) {
	g := namedGroup(t)
	var told atomic.Int32
	g.auth("a").OnStationsChanged(func() { told.Add(1) })
	g.clk.advance(longestWait)
	g.names("a")
	if n := told.Load(); n != 0 {
		t.Errorf("listing the stations told of %d changes, want none", n)
	}
}
