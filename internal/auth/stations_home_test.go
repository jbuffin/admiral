// The home station: set through its route, mirrored to the config file and spread to every member.
package auth_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

// id is station k's id, and "" for no station.
func id(k string) string { return strings.Repeat(k, 32) }

func (g *group) putHome(k, body string) (int, string) {
	g.t.Helper()
	rec := g.local(k, "PUT", "/api/home-station", body)
	return rec.Code, rec.Body.String()
}

// setHome makes station home the home station through station k; "" clears it.
func (g *group) setHome(k, home string) {
	g.t.Helper()
	if code, body := g.putHome(k, `{"station":"`+id(home)+`"}`); code != http.StatusOK {
		g.t.Fatalf("PUT /api/home-station %q on %s: %d %s, want 200", home, k, code, body)
	}
}

func (g *group) mirror(k string) (mirror string, wrote []string) {
	g.set(k, func(m *member) { mirror, wrote = m.mirror, slices.Clone(m.wrote) })
	return mirror, wrote
}

// storedHome restarts station k over a config file naming no real station, and returns what the start writes there.
func (g *group) storedHome(k string) string {
	g.t.Helper()
	g.set(k, func(m *member) { m.mirror, m.mirrorErr = "edited by hand", nil })
	g.open(k)
	got, _ := g.mirror(k)
	return got
}

// wantHome checks the config file and then the store of each station; home "" is none.
func (g *group) wantHome(when, home string, on ...string) {
	g.t.Helper()
	for _, k := range on {
		if got, _ := g.mirror(k); got != id(home) {
			g.t.Errorf("%s, the config file of %s has home station %q, want %q", when, k, got, id(home))
		}
		if got := g.storedHome(k); got != id(home) {
			g.t.Errorf("%s, station %s stores home station %q, want %q", when, k, got, id(home))
		}
	}
}

// everyHome has station k set the home station and checks it reached every member.
func (g *group) everyHome(k, home string, on ...string) {
	g.t.Helper()
	g.setHome(k, home)
	g.settle()
	for _, other := range on {
		if got, _ := g.mirror(other); got != id(home) {
			g.t.Fatalf("after %s set %q, the config file of %s has %q, want %q", k, home, other, got, id(home))
		}
	}
}

func TestHomeStationSetOrClearedReachesEveryMember(t *testing.T) {
	g := newGroup(t, everyone...)
	g.setHome("a", "c")
	g.deliver("a")
	g.wantHome("after a set it", "c", everyone...)
	g.setHome("b", "")
	g.settle()
	g.wantHome("after b cleared it", "", everyone...)
}

func TestHomeStationRouteAnswersWithTheConfigView(t *testing.T) {
	g := newGroup(t, everyone...)
	for _, home := range []string{"a", "b", ""} {
		code, body := g.putHome("a", `{"station":"`+id(home)+`"}`)
		var got map[string]string
		want := map[string]string{"config_of": "a", "home_station": id(home)}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || !maps.Equal(got, want) {
			t.Errorf("PUT home station %q: %d %s, want 200 with %v", home, code, body, want)
		}
		if mirror, wrote := g.mirror("a"); len(wrote) == 0 || mirror != id(home) {
			t.Errorf("PUT home station %q left %q in the config file after writes %q", home, mirror, wrote)
		}
	}
}

// refusedPut checks that a PUT on station a with home station c answers status and changes nothing anywhere.
func refusedPut(t *testing.T, body string, mirrorErr error, status int) {
	t.Helper()
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	sent := len(g.changesTo("b"))
	g.set("a", func(m *member) { m.mirrorErr = mirrorErr })
	wantRefused(t, g.local("a", "PUT", "/api/home-station", body), status)
	g.settle()
	if got := len(g.changesTo("b")); got != sent {
		t.Errorf("a refused PUT sent b %d changes, want none", got-sent)
	}
	g.wantHome("after the refused PUT", "c", everyone...)
}

func TestHomeStationRouteRefusesAStationThatIsNotPaired(t *testing.T) {
	refusedPut(t, `{"station":"`+id("d")+`"}`, nil, http.StatusUnprocessableEntity)
}

// A station's set arrives as a change, so its queue keeps the order.
func TestHomeStationRouteRefusesAStationsToken(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	url := g.srv.URL + "/from/b/to/" + g.members["a"].node.Name + "/api/home-station"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, url, strings.NewReader(`{"station":"`+id("b")+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+peerToken("b", "a"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("b's token set the home station on a: %d, want 403", resp.StatusCode)
	}
	g.settle()
	g.wantHome("after a station's PUT", "c", everyone...)
}

func TestHomeStationRouteRefusesABadBody(t *testing.T) {
	for name, body := range map[string]string{
		"no station":                 `{}`,
		"a station that is a number": `{"station":5}`,
		"not JSON":                   `station=b`,
	} {
		t.Run(name, func(t *testing.T) { refusedPut(t, body, nil, http.StatusBadRequest) })
	}
}

func TestHomeStationRouteWhenTheConfigFileCannotBeWritten(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
	}{
		"a conflict":    {fmt.Errorf("config.json is invalid: %w", auth.ErrMirrorConflict), http.StatusConflict},
		"another error": {errors.New("disk full"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) { refusedPut(t, `{"station":"`+id("b")+`"}`, c.err, c.status) })
	}
}

func TestHomeStationRoutePutsTheConfigFileBackWhenTheStoreFails(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	sent := len(g.changesTo("b"))
	_, before := g.mirror("a")
	restore := g.readOnly("a")
	wantRefused(t, g.local("a", "PUT", "/api/home-station", `{"station":"`+id("b")+`"}`), http.StatusInternalServerError)
	restore()
	if _, wrote := g.mirror("a"); !slices.Equal(wrote[len(before):], []string{id("b"), id("c")}) {
		t.Errorf("writes of the config file = %q, want b's id and then c's put back", wrote[len(before):])
	}
	g.settle()
	if got := len(g.changesTo("b")); got != sent {
		t.Errorf("the failed PUT sent b %d changes, want none", got-sent)
	}
	g.wantHome("after the failed PUT", "c", everyone...)
}

func TestHomeStationSetsMadeAtOnceEndTheSameOnEveryMember(t *testing.T) {
	t.Run("equal versions, the higher setting station wins", func(t *testing.T) {
		g := newGroup(t, everyone...)
		g.setHome("a", "c")
		g.setHome("b", "a")
		g.settle()
		g.wantHome("once settled", "a", everyone...)
	})
	t.Run("the higher version wins over the higher setting station", func(t *testing.T) {
		g := newGroup(t, everyone...)
		g.setHome("a", "b")
		g.setHome("a", "c")
		g.setHome("b", "a")
		g.settle()
		g.wantHome("once settled", "c", everyone...)
	})
}

func TestHomeStationSetReceivedAgainOrLateChangesNothing(t *testing.T) {
	g := newGroup(t, everyone...)
	g.setHome("a", "b")
	g.deliver("a")
	kind, old := g.linkChange("b")
	g.setHome("a", "c")
	g.later("a")
	_, current := g.linkChange("b")
	g.redeliver(kind, current)
	g.wantHome("after the same set again", "c", "b")
	g.redeliver(kind, old)
	g.wantHome("after an older set", "c", "b")
}

// editedHome is a copy of a received set of station c, with every number raised so that it counts as newer, and c replaced.
func editedHome(t *testing.T, payload map[string]any, home any) map[string]any {
	t.Helper()
	out := map[string]any{}
	found := false
	for key, v := range payload {
		if n, ok := v.(float64); ok {
			v = n + 100
		}
		if v == id("c") {
			v, found = home, true
		}
		out[key] = v
	}
	if !found {
		t.Fatalf("the change carries no home station: %v", payload)
	}
	return out
}

func TestHomeStationReceivedSet(t *testing.T) {
	// b holds the set a made naming c.
	sent := func(t *testing.T) (*group, string, map[string]any) {
		g := newGroup(t, everyone...)
		g.setHome("a", "c")
		g.deliver("a")
		kind, payload := g.linkChange("b")
		return g, kind, payload
	}
	// The member that added station d may not have reached this one yet.
	for name, home := range map[string]string{"takes a station it does not know": "d", "takes a newer unset one": ""} {
		t.Run(name, func(t *testing.T) {
			g, kind, payload := sent(t)
			g.redeliver(kind, editedHome(t, payload, id(home)))
			g.wantHome("after a newer set", home, "b")
		})
	}
	t.Run("drops an id that is no station id", func(t *testing.T) {
		g, kind, payload := sent(t)
		g.redeliver(kind, editedHome(t, payload, "not-a-station"))
		g.wantHome("after a set that breaks the rules", "c", "b")
	})
	// A set made after it would wrap to version 0, which no member takes.
	t.Run("drops the highest version", func(t *testing.T) {
		g, kind, payload := sent(t)
		top := editedHome(t, payload, id("a"))
		for key, v := range top {
			if _, number := v.(float64); number {
				top[key] = uint64(math.MaxUint64)
			}
		}
		g.redeliver(kind, top)
		g.wantHome("after the highest version", "c", "b")
	})
	t.Run("drops what is not a set", func(t *testing.T) {
		g, kind, _ := sent(t)
		g.redeliver(kind, 5)
		g.wantHome("after a payload it cannot read", "c", "b")
	})
}

func TestHomeStationIsKeptWhenTheReceiversConfigFileCannotBeWritten(t *testing.T) {
	g := newGroup(t, everyone...)
	g.set("b", func(m *member) { m.mirrorErr = errors.New("disk full") })
	g.setHome("a", "c")
	if err := g.auth("a").SendChange(g.members["b"].id, testKind, "next"); err != nil {
		t.Fatal(err)
	}
	g.deliver("a")
	if _, wrote := g.mirror("b"); !slices.Contains(wrote, id("c")) {
		t.Fatalf("b tried writes %q, want c's id", wrote)
	}
	g.wantApplied("b", "after a set its config file refused", "a:next")
	g.set("b", func(m *member) { m.mirrorErr = nil })
	g.open("b")
	g.wantHome("once b restarted", "c", "b")
}

func TestHomeStationReachesAStationAddedLater(t *testing.T) {
	g := newGroup(t, everyone...)
	g.setHome("a", "b")
	g.settle()
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.settle()
	g.wantHome("after d joined", "b", "a", "b", "c", "d")
}

// A station that left a group keeps its set, with a version that may be higher than the new group's.
func TestHomeStationOfALoneStationGivesWayToTheGroupItJoins(t *testing.T) {
	for name, group := range map[string]string{"a group with a home station": "b", "a group with none": ""} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, everyone...)
			g.join("d", alice)
			g.join("e", alice)
			g.pair("d", "e")
			g.pair("e", "d")
			g.everyHome("d", "e", "d")
			g.everyHome("d", "d", "d")
			if rec := g.local("d", "DELETE", "/api/stations/"+id("e")); rec.Code != http.StatusNoContent {
				t.Fatalf("d leaves e: %d %s", rec.Code, rec.Body)
			}
			if group != "" {
				g.everyHome("a", group, everyone...)
			}
			g.mustAdd("a", "d")
			g.settle()
			all := []string{"a", "b", "c", "d"}
			g.wantHome("after d joined", group, all...)

			// A joiner that kept its own higher version would drop the group's next set.
			g.setHome("a", "c")
			g.settle()
			g.wantHome("after the group's next set", "c", all...)
		})
	}
}

func TestHomeStationOverwritesTheConfigFileAtStart(t *testing.T) {
	g := newGroup(t, everyone...)
	g.set("b", func(m *member) { m.mirror = id("a") })
	g.open("b")
	if got, _ := g.mirror("b"); got != "" {
		t.Errorf("with no home station, a start left %q in the config file, want \"\"", got)
	}
	g.everyHome("a", "c", everyone...)
	_, before := g.mirror("b")
	g.open("b")
	if _, wrote := g.mirror("b"); len(wrote) != len(before) {
		t.Errorf("a start over a matching config file wrote %q", wrote[len(before):])
	}
	g.set("b", func(m *member) { m.mirror = id("a") })
	g.open("b")
	if got, _ := g.mirror("b"); got != id("c") {
		t.Errorf("a start left %q in the config file, want the home station %q", got, id("c"))
	}
}

func TestHomeStationStartGoesOnWhenTheConfigFileCannotBeWritten(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	_, before := g.mirror("b")
	g.set("b", func(m *member) { m.mirror, m.mirrorErr = id("a"), auth.ErrMirrorConflict })
	g.open("b") // fails the test when auth.New does
	if _, wrote := g.mirror("b"); !slices.Equal(wrote[len(before):], []string{id("c")}) {
		t.Errorf("a start tried writes %q, want the home station %q", wrote[len(before):], id("c"))
	}
}

func TestHomeStationIsClearedByRemovingIt(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	if rec := g.local("a", "DELETE", "/api/stations/"+id("c")); rec.Code != http.StatusNoContent {
		t.Fatalf("a removes c: %d %s", rec.Code, rec.Body)
	}
	g.settle()
	g.wantHome("after a removed the home station", "", "a", "b")
}

func TestHomeStationStaysWhenAnotherStationIsRemoved(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	if rec := g.local("a", "DELETE", "/api/stations/"+id("b")); rec.Code != http.StatusNoContent {
		t.Fatalf("a removes b: %d %s", rec.Code, rec.Body)
	}
	g.settle()
	g.wantHome("after a removed another station", "c", "a", "c")
}

// A config file cleared over a store that still names the station would be written back at the next start.
func TestHomeStationConfigFileIsLeftWhenTheClearCannotBeStored(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	_, before := g.mirror("a")
	// A directory in the store file's place fails this store's write and no other.
	store := filepath.Join(g.members["a"].home, "station-home.json")
	saved, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(store), os.Mkdir(store, 0o700)); err != nil {
		t.Fatal(err)
	}
	if rec := g.local("a", "DELETE", "/api/stations/"+id("c")); rec.Code != http.StatusNoContent {
		t.Errorf("a removes the home station while its store refuses writes: %d %s, want 204", rec.Code, rec.Body)
	}
	if _, wrote := g.mirror("a"); len(wrote) != len(before) {
		t.Errorf("a clear that could not be stored wrote %q to the config file", wrote[len(before):])
	}
	if err := errors.Join(os.Remove(store), os.WriteFile(store, saved, 0o600)); err != nil {
		t.Fatal(err)
	}
	g.wantHome("after the failed clear", "c", "a")
}

func TestHomeStationRemovalGoesThroughWhenTheClearFails(t *testing.T) {
	g := newGroup(t, everyone...)
	g.everyHome("a", "c", everyone...)
	_, before := g.mirror("a")
	g.set("a", func(m *member) { m.mirrorErr = errors.New("disk full") })
	if rec := g.local("a", "DELETE", "/api/stations/"+id("c")); rec.Code != http.StatusNoContent {
		t.Errorf("a removes the home station while its config file refuses writes: %d %s, want 204", rec.Code, rec.Body)
	}
	if _, wrote := g.mirror("a"); !slices.Equal(wrote[len(before):], []string{""}) {
		t.Errorf("the removal tried writes %q, want one clear", wrote[len(before):])
	}
	if rec := g.local("a", "GET", "/api/stations"); strings.Contains(rec.Body.String(), id("c")) {
		t.Errorf("a still lists the removed station: %s", rec.Body)
	}
}
