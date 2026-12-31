package auth_test

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// claims rewrites every pairing request to station k so that its sender claims the largest pairing id for itself.
func (g *group) claims(k string) {
	g.t.Helper()
	g.set(k, func(m *member) {
		h := m.h
		m.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/api/v1/stations/pair") {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					g.t.Errorf("read the pairing request: %v", err)
				}
				body["sponsor_joined"] = json.RawMessage(strconv.FormatInt(math.MaxInt64, 10))
				raw, err := json.Marshal(body)
				if err != nil {
					g.t.Errorf("rewrite the pairing request: %v", err)
				}
				r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
			}
			h.ServeHTTP(w, r)
		})
	})
}

func TestStationGroupAJoinAStationSendsAboutItselfIsNotTaken(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	b := g.members["b"]
	if err := g.auth("b").SendChange(id("c"), "station-join", map[string]any{
		"station": map[string]any{"id": id("b"), "name": "Station b"},
		"node":    map[string]any{"login": b.node.Login, "nodeId": b.node.StableID, "nodeName": b.node.Name},
		"token":   g.token("c", "b"), "joined": int64(math.MaxInt64),
	}); err != nil {
		t.Fatal(err)
	}
	g.settle()
	token := g.token("b", "c")

	g.remove("a", "b")
	g.settle()

	g.wantSameGroup("after removing b", []string{"a", "c"}, "a", "c")
	g.wantGone("b", "c", token, "station_removed")
}

func TestStationGroupASponsorsClaimAboutItselfDoesNotSurviveItsRemoval(t *testing.T) {
	g := joinedGroup(t, "a", "b")
	g.join("d", alice)
	g.claims("d")
	g.mustAdd("b", "d")
	g.settle()

	g.remove("a", "b")
	g.settle()

	g.wantSameGroup("after removing b", []string{"a", "d"}, "a", "d")
}

func TestStationGroupRemovingYourOwnSponsorReachesMembersThatHoldItsID(t *testing.T) {
	g := joinedGroup(t, "a", "b")
	g.join("d", alice)
	g.mustAdd("b", "d")
	g.settle()

	g.remove("d", "b")
	g.settle()

	g.wantSameGroup("after removing b", []string{"a", "d"}, "a", "d")
}

func TestStationGroupAStationAddedBackWhileAMemberWasOfflineStaysOnEveryMember(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.offlineDuring([]string{"a"}, func() {
		if rec := g.local("b", "DELETE", "/api/stations/"+id("b")); rec.Code != http.StatusNoContent {
			t.Fatalf("leave: %d %s", rec.Code, rec.Body)
		}
		g.later("c")
	})
	g.mustAdd("a", "b")

	for range 2 {
		for _, k := range everyone {
			g.ping(k)
		}
		g.settle()
	}

	g.wantSameGroup("once every change has arrived", everyone, everyone...)
}

// newGroup pairs without pairing ids, like a group paired before they existed.
func TestStationGroupAPairingWithoutIDsSurvivesALateRemovalOfTheOldOne(t *testing.T) {
	g := newGroup(t, "a", "b", "c", "d")
	g.offlineDuring([]string{"b"}, func() {
		g.remove("a", "d")
		g.later("a")
		g.ping("d")
		g.later("d")
		g.mustAdd("c", "d")
		g.later("c")
	})
	g.later("c")
	g.later("a")
	g.settle()

	all := []string{"a", "b", "c", "d"}
	g.wantSameGroup("once the late removal has arrived", all, all...)
}
