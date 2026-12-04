// Recent launch stations: kept newest first, spread to every member and listed with the stations.
package auth_test

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// recent is the keys of the stations that station k lists as recent.
func (g *group) recent(k string) []string {
	g.t.Helper()
	rec := g.local(k, "GET", "/api/stations")
	var l struct{ Recent *[]string }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &l) != nil || l.Recent == nil {
		g.t.Fatalf("GET /api/stations on %s has no list of recent stations: %d %s", k, rec.Code, rec.Body)
	}
	out := []string{}
	for _, id := range *l.Recent {
		out = append(out, g.keyOf(id))
	}
	return out
}

func (g *group) wantRecent(when string, on []string, want ...string) {
	g.t.Helper()
	for _, k := range on {
		if got := g.recent(k); !slices.Equal(got, want) {
			g.t.Errorf("%s, station %s lists recent %v, want %v", when, k, got, want)
		}
	}
}

// launchedOn is what station k is told after each launch through it that started a ship on one of targets.
func (g *group) launchedOn(k string, targets ...string) {
	g.t.Helper()
	for _, target := range targets {
		if err := g.auth(k).RecordLaunch(strings.Repeat(target, 32)); err != nil {
			g.t.Fatalf("record a launch on %s at %s: %v", target, k, err)
		}
	}
}

func TestRecentStationsStartEmpty(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.wantRecent("before any launch", []string{"a", "b"})
}

func TestRecentStationsAreTheSameOnEveryMember(t *testing.T) {
	g := newGroup(t, everyone...)
	g.launchedOn("a", "a", "b", "c", "b")
	g.wantRecent("where the launches were made", []string{"a"}, "b", "c", "a")
	g.deliver("a")
	g.wantRecent("after one pass", everyone, "b", "c", "a")
	for _, k := range everyone {
		g.open(k)
	}
	g.wantRecent("after a restart", everyone, "b", "c", "a")
}

func TestRecentStationsKeepTheNewestThreeOnce(t *testing.T) {
	g := newGroup(t, "a", "b", "c", "d")
	g.launchedOn("a", "a", "b", "c")
	g.wantRecent("after three launches", []string{"a"}, "c", "b", "a")
	g.launchedOn("a", "a")
	g.wantRecent("after a repeat", []string{"a"}, "a", "c", "b")
	g.launchedOn("a", "d")
	g.deliver("a")
	g.wantRecent("after a fourth station", []string{"a", "b", "c", "d"}, "d", "a", "c")
}

func TestRecentStationsLeaveOutOneNoLongerPaired(t *testing.T) {
	g := newGroup(t, everyone...)
	g.launchedOn("a", "c", "b")
	if rec := g.local("a", "DELETE", "/api/stations/"+g.members["b"].id); rec.Code != http.StatusNoContent {
		t.Fatalf("a removes b: %d %s", rec.Code, rec.Body)
	}
	g.wantRecent("after removing b", []string{"a"}, "c")
}

func TestRecentStationsChangedAtOnceEndTheSameOnEveryMember(t *testing.T) {
	t.Run("equal versions, the higher station id wins", func(t *testing.T) {
		g := newGroup(t, everyone...)
		g.launchedOn("a", "c")
		g.launchedOn("b", "a")
		g.settle()
		g.wantRecent("once settled", everyone, "a")
	})
	t.Run("the higher version wins over the higher station id", func(t *testing.T) {
		g := newGroup(t, everyone...)
		g.launchedOn("a", "a", "c")
		g.launchedOn("b", "b")
		g.settle()
		g.wantRecent("once settled", everyone, "c", "a")
	})
	t.Run("a launch after receiving a set builds on it", func(t *testing.T) {
		g := newGroup(t, everyone...)
		g.launchedOn("c", "a", "b")
		g.settle()
		g.launchedOn("a", "c")
		g.settle()
		g.wantRecent("once settled", everyone, "c", "b", "a")
	})
}

func TestRecentStationSetReceivedAgainOrLateChangesNothing(t *testing.T) {
	g := newGroup(t, everyone...)
	g.launchedOn("a", "b")
	g.deliver("a")
	kind, old := g.linkChange("b")
	g.launchedOn("a", "c")
	g.later("a")
	_, current := g.linkChange("b")
	g.redeliver(kind, current)
	g.wantRecent("after the same set again", []string{"b"}, "c", "b")
	g.redeliver(kind, old)
	g.wantRecent("after an older set", []string{"b"}, "c", "b")
}

// editedRecents is a copy of a received set with every number raised, so that it counts as newer, and its stations edited.
func editedRecents(t *testing.T, payload map[string]any, stations ...string) map[string]any {
	t.Helper()
	out := map[string]any{}
	found := false
	for key, v := range payload {
		switch n := v.(type) {
		case float64:
			v = n + 100
		case []any:
			v, found = stations, true
		}
		out[key] = v
	}
	if !found {
		t.Fatalf("the change carries no list of stations: %v", payload)
	}
	return out
}

func TestReceivedRecentStationSet(t *testing.T) {
	a, b, c := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	d := strings.Repeat("d", 32)
	// b holds the set naming a alone.
	sent := func(t *testing.T) (*group, string, map[string]any) {
		g := newGroup(t, everyone...)
		g.launchedOn("a", "a")
		g.deliver("a")
		kind, payload := g.linkChange("b")
		return g, kind, payload
	}
	t.Run("takes a newer one", func(t *testing.T) {
		g, kind, payload := sent(t)
		g.redeliver(kind, editedRecents(t, payload, c, b, a))
		g.wantRecent("after a newer set", []string{"b"}, "c", "b", "a")
	})
	// The member that added station d may not have reached this one yet.
	t.Run("keeps a station it does not know and lists it once paired", func(t *testing.T) {
		g, kind, payload := sent(t)
		g.redeliver(kind, editedRecents(t, payload, d, c))
		g.wantRecent("before pairing with d", []string{"b"}, "c")
		g.join("d", alice)
		g.pair("b", "d")
		g.wantRecent("once paired with d", []string{"b"}, "d", "c")
	})
	for name, stations := range map[string][]string{
		"an id that is no station id": {c, "not-a-station"},
		"more than three stations":    {a, b, c, d},
		"a station twice":             {c, c},
	} {
		t.Run("drops one with "+name, func(t *testing.T) {
			g, kind, payload := sent(t)
			g.redeliver(kind, editedRecents(t, payload, stations...))
			g.wantRecent("after a set that breaks the rules", []string{"b"}, "a")
		})
	}
	// A launch after it would wrap to version 0, which no member takes.
	t.Run("drops one with the highest version", func(t *testing.T) {
		g, kind, payload := sent(t)
		top := editedRecents(t, payload, c)
		for key, v := range top {
			if _, number := v.(float64); number {
				top[key] = uint64(math.MaxUint64)
			}
		}
		g.redeliver(kind, top)
		g.wantRecent("after the highest version", []string{"b"}, "a")
	})
	t.Run("drops what is not a set", func(t *testing.T) {
		g, kind, _ := sent(t)
		g.redeliver(kind, 5)
		g.wantRecent("after a payload it cannot read", []string{"b"}, "a")
	})
}

func TestStationAddedLaterGetsTheGroupsRecentStations(t *testing.T) {
	g := newGroup(t, everyone...)
	g.launchedOn("a", "b", "c")
	g.settle()
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.settle()
	g.wantRecent("after joining", []string{"a", "b", "c", "d"}, "c", "b")
}

// A station that left a group keeps its set, with a version that may be higher than the new group's.
func TestStationAddedWithOldRecentStationsTakesTheGroups(t *testing.T) {
	for name, c := range map[string]struct{ before, then []string }{
		"a group that has launched": {before: []string{"b"}, then: []string{"c", "b"}},
		"a group that has not":      {then: []string{"c"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, everyone...)
			g.join("d", alice)
			g.join("e", alice)
			g.pair("d", "e")
			g.pair("e", "d")
			g.launchedOn("d", "d", "e", "d", "e", "d")
			g.settle()
			if rec := g.local("d", "DELETE", "/api/stations/"+g.members["e"].id); rec.Code != http.StatusNoContent {
				t.Fatalf("d leaves e: %d %s", rec.Code, rec.Body)
			}
			g.launchedOn("a", c.before...)
			g.settle()
			g.mustAdd("a", "d")
			g.settle()
			group := []string{"a", "b", "c", "d"}
			g.wantRecent("after joining", group, c.before...)

			// A joiner that kept its own higher version would drop the group's next launch.
			g.launchedOn("a", "c")
			g.settle()
			g.wantRecent("after the group's next launch", group, c.then...)
		})
	}
}

func TestStationAddedAgainKeepsItsNewerRecentStations(t *testing.T) {
	g := newGroup(t, everyone...)
	g.launchedOn("a", "a")
	g.settle()
	g.launchedOn("b", "c") // a has not received it.
	g.mustAdd("a", "b")
	g.deliver("a")
	g.wantRecent("after a added it again with an older set", []string{"b"}, "c", "a")
}
