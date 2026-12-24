package auth_test

// What a group join's writes tell OnStationsChanged listeners, and which station sockets they close.

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
	"github.com/jbuffin/admiral/internal/testexe"
)

// stationChanges is one listener's calls, each holding what PairedStations gave inside it.
type stationChanges chan []auth.PairedStation

func (g *group) listen(k string) stationChanges {
	a := g.auth(k)
	calls := make(stationChanges, 16)
	a.OnStationsChanged(func() { calls <- a.PairedStations() })
	return calls
}

// want takes exactly n calls: call it after the last write, so an extra one has already arrived.
func (c stationChanges) want(t *testing.T, when string, n int) [][]auth.PairedStation {
	t.Helper()
	var got [][]auth.PairedStation
	deadline := time.After(5 * time.Second)
	for len(got) < n {
		select {
		case s := <-c:
			got = append(got, s)
		case <-deadline:
			t.Fatalf("%s: the listener was called %d times, want %d", when, len(got), n)
		}
	}
	if extra := len(c); extra > 0 {
		t.Fatalf("%s: the listener was called %d times, want %d", when, n+extra, n)
	}
	return got
}

func (g *group) paired(list []auth.PairedStation) []string {
	keys := []string{}
	for _, s := range list {
		keys = append(keys, g.keyOf(s.ID))
	}
	slices.Sort(keys)
	return keys
}

func (g *group) tokenFor(list []auth.PairedStation, k string) string {
	for _, s := range list {
		if s.ID == g.members[k].id {
			return s.Token
		}
	}
	return ""
}

// sentToken is the token in the last change of kind that station k received from sender.
func (g *group) sentToken(k, sender, kind string) string {
	g.t.Helper()
	token := ""
	for _, r := range g.received(k) {
		var c struct {
			Kind    string
			Payload struct{ Token string }
		}
		if r.from == sender && json.Unmarshal([]byte(r.body), &c) == nil && c.Kind == kind {
			token = c.Payload.Token
		}
	}
	if token == "" {
		g.t.Fatalf("station %s received no %s change from %s", k, kind, sender)
	}
	return token
}

// wantAnswer checks how station k answered the last change it received from sender.
func (g *group) wantAnswer(k, sender, when string, status int) {
	g.t.Helper()
	got := 0
	for _, r := range g.received(k) {
		if r.from == sender && strings.HasSuffix(r.path, "/stations/changes") {
			got = r.status
		}
	}
	if got != status {
		g.t.Fatalf("%s: station %s answered %s's change with %d, want %d", when, k, sender, got, status)
	}
}

// readOnly stops station k saving anything until the returned func is called.
func (g *group) readOnly(k string) func() {
	testexe.NeedFileModes(g.t)
	g.t.Helper()
	home := g.members[k].home
	chmod := func(mode os.FileMode) {
		if err := os.Chmod(home, mode); err != nil {
			g.t.Fatal(err)
		}
	}
	chmod(0o500)
	g.t.Cleanup(func() { chmod(0o700) })
	return func() { chmod(0o700) }
}

// joinOf is the news that station k joined, as another member sends it, on node nodeID.
func (g *group) joinOf(k, nodeID, token string) map[string]any {
	m := g.members[k]
	return map[string]any{
		"station": station.Identity{ID: m.id, Name: "Station " + k},
		"node":    map[string]string{"login": m.node.Login, "nodeId": nodeID, "nodeName": m.node.Name},
		"token":   token,
	}
}

func (g *group) sendChange(from, to, kind string, payload any) {
	g.t.Helper()
	if err := g.auth(from).SendChange(g.members[to].id, kind, payload); err != nil {
		g.t.Fatalf("SendChange %s to %s: %v", from, to, err)
	}
	g.deliver(from)
}

func TestStationJoinTellsTheJoiningStationsListenersOfEachRecordItWrites(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	calls := g.listen("d")

	g.mustAdd("a", "d")
	got := calls.want(t, "after the pair, which records the sponsor and then the members", 2)
	if keys := g.paired(got[1]); !slices.Equal(keys, []string{"a", "b", "c"}) {
		t.Errorf("when told of the members, the listener read %v, want a, b and c", keys)
	}

	g.deliver("a")
	for _, k := range []string{"b", "c"} {
		g.deliver(k)
		g.wantAnswer("d", k, "the member's token", http.StatusNoContent)
		list := calls.want(t, "after "+k+"'s token arrived", 1)[0]
		sent := g.sentToken("d", k, "station-join-token")
		if token := g.tokenFor(list, k); token != sent {
			t.Errorf("when told of %s's token, the listener read %q, want the token %s sent", k, token, k)
		}
	}
}

func TestStationJoinTellsEachMembersListenersOnce(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.mustAdd("a", "d")
	b, c := g.listen("b"), g.listen("c")

	g.deliver("a")
	for k, calls := range map[string]stationChanges{"b": b, "c": c} {
		g.wantAnswer(k, "a", "the join", http.StatusNoContent)
		got := calls.want(t, "on "+k+" after the join", 1)[0]
		if keys := g.paired(got); !slices.Contains(keys, "d") {
			t.Errorf("when told, %s's listener read %v, want d among them", k, keys)
		}
	}
}

func TestStationJoinTellsNoListenerOfAMemberJoinThatChangedNothing(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.join("d", alice)
	calls := g.listen("b")
	node := g.members["d"].node.StableID

	unlock := g.readOnly("b")
	g.sendChange("a", "b", "station-join", g.joinOf("d", node, "fake-token-d-first"))
	g.wantAnswer("b", "a", "with b unable to save", http.StatusInternalServerError)
	unlock()
	g.later("a")
	g.wantAnswer("b", "a", "once b can save", http.StatusNoContent)
	got := calls.want(t, "after one failed and one saved join", 1)[0]
	if token := g.tokenFor(got, "d"); token != "fake-token-d-first" {
		t.Errorf("when told, the listener read token %q for d", token)
	}

	g.sendChange("a", "b", "station-join", g.joinOf("d", "nElsewhere", "fake-token-d-elsewhere"))
	g.wantAnswer("b", "a", "a join naming another node", http.StatusNoContent)
	g.sendChange("a", "b", "station-join", g.joinOf("d", node, "fake-token-d-second"))
	g.wantAnswer("b", "a", "a join from d's own node", http.StatusNoContent)
	got = calls.want(t, "after a refused join and a saved one", 1)[0]
	if token := g.tokenFor(got, "d"); token != "fake-token-d-second" {
		t.Errorf("when told, the listener read token %q for d, want the saved join's", token)
	}
}

func TestStationJoinTellsNoListenerOfAMemberTokenThatChangedNothing(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.deliver("a")
	calls := g.listen("d")

	unlock := g.readOnly("d")
	g.deliver("b")
	g.wantAnswer("d", "b", "with d unable to save", http.StatusInternalServerError)
	unlock()
	g.later("b")
	g.wantAnswer("d", "b", "once d can save", http.StatusNoContent)
	token := g.tokenFor(calls.want(t, "after one failed and one saved token", 1)[0], "b")

	g.sendChange("b", "d", "station-join-token", map[string]string{"token": token})
	g.wantAnswer("d", "b", "the same token again", http.StatusNoContent)
	g.sendChange("b", "d", "station-join-token", map[string]string{"token": "fake-token-b-renewed"})
	g.wantAnswer("d", "b", "a new token", http.StatusNoContent)
	got := calls.want(t, "after the same token and then a new one", 1)[0]
	if now := g.tokenFor(got, "b"); now != "fake-token-b-renewed" {
		t.Errorf("when told, the listener read token %q for b, want the new one", now)
	}
}

func TestStationJoinWithNoMembersTellsListenersOnlyOfTheSponsor(t *testing.T) {
	g := newGroup(t, "b")
	g.join("a", alice)
	g.join("d", alice)
	calls := g.listen("d")

	g.mustAdd("a", "d")
	calls.want(t, "after a pair of two stations", 1)

	// b joins a's side, so the next pair names it as a member.
	g.pair("a", "b")
	g.pair("b", "a")
	g.mustAdd("a", "d")
	calls.want(t, "after pairing again with one member", 2)
}

func TestStationJoinAgainClosesTheSocketsOfEveryMemberItGivesANewToken(t *testing.T) {
	g := newGroup(t, "a", "b", "c", "d")
	dial := socketServer(t, g.auth("d"))
	b, _ := dial(peerToken("b", "d"), g.members["b"].ip)
	c, _ := dial(peerToken("c", "d"), g.members["c"].ip)

	g.mustAdd("a", "d")
	wantClosed(t, b, "b's socket after d gave b a new token")
	wantClosed(t, c, "c's socket after d gave c a new token")
}

func TestStationJoinClosesTheJoinedStationsOldSocketsOnAMember(t *testing.T) {
	g := newGroup(t, "a", "b", "c", "d")
	dial := socketServer(t, g.auth("b"))
	c, _ := dial(peerToken("c", "b"), g.members["c"].ip)
	d, _ := dial(peerToken("d", "b"), g.members["d"].ip)

	g.mustAdd("a", "d")
	g.deliver("a")
	g.wantAnswer("b", "a", "the join", http.StatusNoContent)
	wantClosed(t, d, "d's socket after b recorded d's new token")
	wantOpen(t, c, "c's socket after d joined again")
}

func TestStationJoinTokenKeepsTheSocketsOfTheMemberThatSentIt(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.join("d", alice)
	g.mustAdd("a", "d")
	g.deliver("a")
	// b may call d with the token d minted for it before d can call b.
	c, who := socketServer(t, g.auth("d"))(g.sentToken("b", "a", "station-join"), g.members["b"].ip)
	if who != g.members["b"].id {
		t.Fatalf("the socket is station %q, want b", who)
	}
	calls := g.listen("d")

	g.deliver("b")
	g.wantAnswer("d", "b", "b's token", http.StatusNoContent)
	calls.want(t, "after b's token arrived", 1)
	wantOpen(t, c, "b's socket after d saved the token to call b")
}
