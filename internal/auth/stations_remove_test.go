// Removing a station and leaving the group, run through a group of stations in one process.
package auth_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/jbuffin/admiral/internal/auth"
)

const (
	removeKind = "station-remove"
	leavePath  = "/api/v1/stations/leave"
)

type removalLine struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// joinedGroup is a group whose members paired by code, so each pairing has its own id and tokens.
func joinedGroup(t *testing.T, keys ...string) *group {
	t.Helper()
	g := newGroup(t)
	for _, k := range keys {
		g.join(k, alice)
	}
	for _, k := range keys[1:] {
		g.mustAdd(keys[0], k)
		g.settle()
	}
	return g
}

func (g *group) remove(from, k string) {
	g.t.Helper()
	if rec := g.local(from, "DELETE", "/api/stations/"+id(k)); rec.Code != http.StatusNoContent {
		g.t.Fatalf("remove %s on %s: %d %s, want 204", k, from, rec.Code, rec.Body)
	}
}

// self is what station k says about itself.
func (g *group) self(k string) (name string, removed *removalLine) {
	g.t.Helper()
	rec := g.local(k, "GET", "/api/stations")
	var out struct {
		Self struct {
			Name    string       `json:"name"`
			Removed *removalLine `json:"removed"`
		} `json:"self"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		g.t.Fatalf("GET /api/stations on %s: %d %s", k, rec.Code, rec.Body)
	}
	return out.Self.Name, out.Self.Removed
}

// wantRemovedBy checks that k shows only itself and the removal line naming by.
func (g *group) wantRemovedBy(k, by, when string) {
	g.t.Helper()
	g.wantListed(k, when)
	_, line := g.self(k)
	if line == nil || line.By != "Station "+by || line.At.IsZero() {
		g.t.Errorf("%s, station %s has removal line %+v, want one by Station %s with a time", when, k, line, by)
	}
}

func (g *group) wantNoRemovalLine(k, when string) {
	g.t.Helper()
	if _, line := g.self(k); line != nil {
		g.t.Errorf("%s, station %s has removal line %+v, want none", when, k, line)
	}
}

// ping queues a change from from to every station it lists, so that it calls them.
func (g *group) ping(from string) {
	g.t.Helper()
	for _, to := range g.listed(from) {
		g.send(from, to, "ping")
	}
}

// token is what from presents to to, read off a call it makes.
func (g *group) token(from, to string) string {
	g.t.Helper()
	g.send(from, to, "which token")
	g.later(from)
	for _, r := range slices.Backward(g.received(to)) {
		if r.from == from && r.authorization != "" {
			return strings.TrimPrefix(r.authorization, "Bearer ")
		}
	}
	g.t.Fatalf("%s never called %s with a token", from, to)
	return ""
}

// as is a request from station from's computer to station to, with token.
func (g *group) as(from, to, token, method, path, body string) (int, []byte) {
	g.t.Helper()
	req, err := http.NewRequestWithContext(g.t.Context(), method, g.srv.URL+"/from/"+from+"/to/"+g.members[to].node.Name+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatalf("%s %s from %s to %s: %v", method, path, from, to, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp.StatusCode, out
}

type gone struct {
	Code   string `json:"code"`
	By     string `json:"by"`
	At     string `json:"at"`
	Joined int64  `json:"joined"`
}

// wantGone checks that to tells from, holding token, that its pairing has ended.
func (g *group) wantGone(from, to, token, code string) []byte {
	g.t.Helper()
	status, body := g.as(from, to, token, "GET", "/api/v1/stations", "")
	var got gone
	if status != http.StatusGone || json.Unmarshal(body, &got) != nil || got.Code != code {
		g.t.Fatalf("%s calls %s: %d %s, want 410 %s", from, to, status, body, code)
	}
	return body
}

// holding queues every change from from to the stations in down, then brings them back.
func (g *group) offlineDuring(down []string, f func()) {
	g.t.Helper()
	for _, k := range down {
		g.offline(k, true)
	}
	f()
	for _, k := range down {
		g.offline(k, false)
	}
}

func TestRemovingAStationFromAnyMemberReachesEveryOther(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d")
	g.offlineDuring([]string{"c"}, func() {
		g.remove("d", "b")
		g.later("d")
		g.wantSameGroup("with c offline", []string{"a", "d"}, "a", "c", "d")
		g.wantListed("c", "while offline", "a", "b", "d")
	})

	g.settle()

	g.wantSameGroup("once c is back", []string{"a", "c", "d"}, "a", "c", "d")
}

func TestRemovingAnOfflineStationClearsItWhenItReturns(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.offlineDuring([]string{"b"}, func() {
		g.remove("a", "b")
		g.settle()
	})
	g.wantListed("b", "before it calls anyone", "a", "c")

	g.ping("b")
	g.settle()

	g.wantRemovedBy("b", "a", "once a member has refused its token")
	g.wantSameGroup("after it", []string{"a", "c"}, "a", "c")
}

func TestARemovedStationClearsItsHomeLinksRecentsAndName(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.members["b"].extra = []auth.Option{auth.WithDefaultName(func() string { return "b-computer" })}
	g.open("b")
	g.link("a", ref("a", "home"), ref("b", "home"))
	g.link("a", ref("a", "work"), ref("b", "work"), ref("c", "work"))
	g.setHome("a", "b")
	g.launchedOn("a", "b", "c")
	g.launchedOn("b", "a")
	g.settle()
	aHeld, bHeld := g.token("a", "b"), g.token("b", "a")

	g.remove("a", "b")
	g.ping("b")
	g.settle()

	g.wantRemovedBy("b", "a", "after it learns")
	if name, _ := g.self("b"); name != "b-computer" {
		t.Errorf("the removed station is named %q, want its computer name", name)
	}
	g.wantLinks("on the removed station", []string{"b"})
	g.wantLinks("among the rest, without its fleets", []string{"a", "c"}, []fleetRef{ref("a", "work"), ref("c", "work")})
	for _, k := range everyone {
		if home, _ := g.mirror(k); home != "" {
			t.Errorf("station %s has home station %q, want none", k, home)
		}
	}
	g.wantRecent("after the removal", []string{"a"}, "c")
	g.wantRecent("on the removed station", []string{"b"})
	for who, token := range map[string]string{"a": aHeld, "b": bHeld} {
		for _, home := range []string{"a", "b"} {
			if found := filesHolding(t, g.members[home].home, token); len(found) != 0 {
				t.Errorf("station %s still keeps the token %s held, in %v", home, who, found)
			}
		}
	}
}

func TestALinkEditedAsAStationIsRemovedLosesThatStationsFleets(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d")
	g.link("a", ref("a", "home"), ref("b", "home"), ref("c", "home"))
	g.settle()
	g.offlineDuring([]string{"c"}, func() {
		g.remove("a", "b")
		g.link("c", ref("c", "work"), ref("d", "home"))
	})

	g.settle()

	of := g.fleetSets("a")
	for _, k := range []string{"c", "d"} {
		if got := g.fleetSets(k); !slices.EqualFunc(got, of, slices.Equal) {
			t.Errorf("station %s has links %v, station a has %v", k, got, of)
		}
	}
	for _, link := range of {
		if slices.ContainsFunc(link, func(f fleetRef) bool { return f.Station == id("b") }) {
			t.Errorf("links still hold a fleet of the removed station: %v", of)
		}
	}
}

func TestARemovalHeardBeforeTheJoinKeepsTheStationOut(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.offlineDuring([]string{"b"}, func() {
		g.mustAdd("a", "d")
		g.later("a")
		g.remove("c", "d")
		g.later("c")
	})

	g.later("c")
	g.later("a")
	g.settle()

	g.wantSameGroup("after the join arrived late", everyone, "a", "b", "c")
}

func TestAnOlderJoinArrivingAfterANewerOneChangesNothing(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.offlineDuring([]string{"b"}, func() {
		g.mustAdd("a", "d")
		g.later("a")
		g.remove("c", "d")
		g.later("c")
		g.ping("d")
		g.later("d")
		g.wantRemovedBy("d", "c", "before it pairs again")
		g.mustAdd("c", "d")
		g.later("c")
	})

	g.later("c")
	g.later("a")
	g.settle()

	all := []string{"a", "b", "c", "d"}
	g.wantSameGroup("after the older join", all, all...)
	g.wantEveryPair("after the older join", "b", "d")
}

func TestALateRemovalDoesNotUndoPairingAgain(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d")
	g.offlineDuring([]string{"b"}, func() {
		g.remove("a", "d")
		g.later("a")
		g.ping("d")
		g.later("d")
		g.wantRemovedBy("d", "a", "before it pairs again")
		g.mustAdd("c", "d")
		g.later("c")
	})

	g.later("c")
	g.later("a")
	g.settle()

	all := []string{"a", "b", "c", "d"}
	g.wantSameGroup("after the late removal", all, all...)
	g.wantEveryPair("after the late removal", "b", "d")
}

func TestPairingAgainIsAFreshJoinThatRestoresNothing(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.members["b"].extra = []auth.Option{auth.WithDefaultName(func() string { return "b-computer" })}
	g.open("b")
	g.link("a", ref("a", "home"), ref("b", "home"))
	g.setHome("a", "b")
	g.launchedOn("a", "b")
	g.settle()
	old := g.token("b", "a")
	g.remove("a", "b")
	g.settle()
	refusal := g.wantGone("b", "a", old, "station_removed")
	g.ping("b")
	g.settle()

	g.mustAdd("a", "b")
	g.settle()
	g.auth("b").PeerRefused(id("a"), old, refusal)

	g.wantSameGroup("after pairing again", everyone, everyone...)
	g.wantNoRemovalLine("b", "after pairing again")
	g.wantLinks("after pairing again", everyone)
	g.wantRecent("after pairing again", []string{"a"})
	if home, _ := g.mirror("a"); home != "" {
		t.Errorf("station a has home station %q after pairing again, want none", home)
	}
}

func TestTwoStationsRemovingEachOtherLeaveTheRestOnOneMembership(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d")
	g.offlineDuring([]string{"d"}, func() {
		g.remove("a", "b")
		g.offline("a", true)
		g.remove("b", "a")
		g.offline("a", false)
		g.later("a")
	})
	g.offlineDuring([]string{"c"}, func() { g.later("b") })

	for range 3 {
		for _, k := range []string{"a", "b", "c", "d"} {
			g.ping(k)
		}
		g.settle()
	}

	g.wantSameGroup("once every change has arrived", []string{"c", "d"}, "c", "d")
}

func TestOnlyTheRemovedPairingIsToldItHasEnded(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	old := g.token("b", "a")

	g.remove("a", "b")

	body := g.wantGone("b", "a", old, "station_removed")
	var got gone
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if at, err := time.Parse(time.RFC3339, got.At); err != nil || got.By != "Station a" || got.Joined <= 0 || at.IsZero() {
		t.Errorf("410 body = %s, want by Station a, an RFC 3339 time and the pairing id", body)
	}
	if status, body := g.as("b", "a", old, "GET", "/api/version", ""); status != http.StatusGone {
		t.Errorf("the probe of a removed station: %d %s, want 410", status, body)
	}
	if status, body := g.as("c", "a", old, "GET", "/api/v1/stations", ""); status != http.StatusUnauthorized {
		t.Errorf("the removed station's token from another computer: %d %s, want 401", status, body)
	}
}

func TestATombstoneOutlastsManyLaterRemovals(t *testing.T) {
	g := newGroup(t, "a", "b")
	for i := range 64 {
		g.repair("a", "b", "fake-token-held-"+strconv.Itoa(i), "fake-token-minted-"+strconv.Itoa(i))
		g.remove("a", "b")
	}

	g.wantGone("b", "a", "fake-token-minted-0", "station_removed")
}

func TestOnlyAKnownRefusalOfTheCurrentPairingClearsAStation(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	current := g.token("b", "a")
	g.offlineDuring([]string{"b"}, func() {
		g.remove("a", "b")
		g.later("a")
	})
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, 0} {
		for _, k := range []string{"a", "c"} {
			g.set(k, func(m *member) { m.status, m.offline = status, status == 0 })
		}
		g.ping("b")
		g.settle()
		g.wantListed("b", "after a "+strconv.Itoa(status)+" answer", "a", "c")
	}
	for _, k := range []string{"a", "c"} {
		g.set(k, func(m *member) { m.status, m.offline = 0, false })
	}

	refusal := g.wantGone("b", "a", current, "station_removed")
	var real map[string]any
	if err := json.Unmarshal(refusal, &real); err != nil {
		t.Fatal(err)
	}
	with := func(field string, value any) []byte {
		changed := map[string]any{}
		for k, v := range real {
			changed[k] = v
		}
		changed[field] = value
		out, err := json.Marshal(changed)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for name, body := range map[string][]byte{
		"an unknown code":        with("code", "station_gone"),
		"a body that is no JSON": []byte("<html>gone</html>"),
		"another pairing's id":   with("joined", 7),
	} {
		g.auth("b").PeerRefused(id("a"), current, body)
		g.wantListed("b", "after "+name, "a", "c")
		g.wantNoRemovalLine("b", "after "+name)
	}

	g.auth("b").PeerRefused(id("a"), current, refusal)

	g.wantRemovedBy("b", "a", "after the refusal")
}

func TestAStationCanRemoveOnlyItself(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	token := g.token("b", "a")

	for _, k := range []string{"c", "b"} {
		if status, body := g.as("b", "a", token, "DELETE", "/api/v1/stations/"+id(k), ""); status != http.StatusForbidden {
			t.Errorf("station b removes %s on a: %d %s, want 403", k, status, body)
		}
	}
	g.wantListed("a", "after a station's removals were refused", "b", "c")
	if rec := g.local("a", "POST", "/api/stations/leave", "{}"); rec.Code != http.StatusForbidden {
		t.Errorf("a person calls the leave route: %d %s, want 403", rec.Code, rec.Body)
	}

	if status, body := g.as("b", "a", token, "POST", leavePath, "{}"); status != http.StatusNoContent {
		t.Fatalf("station b leaves through a: %d %s, want 204", status, body)
	}

	g.wantListed("a", "after b left", "c")
}

func TestLeavingDropsTheStationEverywhereAndShowsNoRemovalLine(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")

	g.remove("c", "c")
	g.settle()

	g.wantListed("c", "after leaving")
	g.wantNoRemovalLine("c", "after leaving")
	g.wantSameGroup("after c left", []string{"a", "b"}, "a", "b")
}

func TestLeavingWithNoMemberReachableReachesEachOneLater(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.offlineDuring([]string{"a", "b"}, func() {
		g.remove("c", "c")
		g.wantListed("c", "after leaving alone")
	})

	for _, k := range []string{"a", "b"} {
		g.send(k, "c", "are you there")
		g.later(k)
	}
	g.settle()

	g.wantSameGroup("after each has called it", []string{"a", "b"}, "a", "b")
	g.wantNoRemovalLine("c", "after leaving")
}

func TestLeavingAgainAfterALostReplyShowsNoRemovalLine(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.offline("b", true)
	g.set("a", func(m *member) { m.loseNext = 1 })

	g.local("c", "DELETE", "/api/stations/"+id("c"))
	if len(g.listed("c")) > 0 {
		g.remove("c", "c")
	}
	g.offline("b", false)
	g.ping("b")
	g.settle()

	g.wantListed("c", "after leaving")
	g.wantNoRemovalLine("c", "after leaving")
	g.wantSameGroup("after c left", []string{"a", "b"}, "a", "b")
}

func TestARemovalChangeThatCannotBeUsedHoldsNothingUp(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	by := func(k string) map[string]any { return map[string]any{"id": id(k), "name": "Station " + k} }
	for _, payload := range []any{
		"not an object",
		map[string]any{"station": id("c"), "joined": 0, "by": by("a"), "at": "2026-01-01T12:00:00Z"},
		map[string]any{"station": id("a"), "joined": 0, "by": by("b"), "at": "2026-01-01T12:00:00Z"},
	} {
		if err := g.auth("b").SendChange(id("a"), removeKind, payload); err != nil {
			t.Fatal(err)
		}
	}
	g.send("b", "a", "next")

	g.later("b")

	g.wantApplied("a", "after three removals it cannot use", "b:next")
	g.wantListed("a", "after them", "b", "c")
}

func TestARemoversNameIsCleanedWhereItArrives(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	old := g.token("c", "a")
	name := "Stu\x07dio\u202e " + strings.Repeat("x", 500)
	if err := g.auth("b").SendChange(id("a"), removeKind, map[string]any{
		"station": id("c"), "joined": 0, "by": map[string]any{"id": id("b"), "name": name}, "at": "2026-01-01T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	g.later("b")

	body := g.wantGone("c", "a", old, "station_removed")
	g.send("c", "a", "am I in")
	g.later("c")

	var got gone
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	_, line := g.self("c")
	if line == nil {
		t.Fatal("station c has no removal line")
	}
	for where, by := range map[string]string{"the 410 body": got.By, "the removal line": line.By} {
		if !strings.HasPrefix(by, "Studio x") || len([]rune(by)) > 100 ||
			strings.ContainsFunc(by, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
			t.Errorf("%s names %q, want it cleaned and capped", where, by)
		}
	}
}

func TestARemovalRunsTheCleanupWhileTheStationIsStillPaired(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	var fail error = errors.New("cannot write")
	ran := map[string][]bool{}
	for _, k := range []string{"a", "c"} {
		g.members[k].extra = []auth.Option{auth.WithRemovalCleanup(func(station string) error {
			paired := slices.ContainsFunc(g.auth(k).PairedStations(), func(s auth.PairedStation) bool { return s.ID == station })
			ran[k] = append(ran[k], station == id("b") && paired)
			return fail
		})}
		g.open(k)
	}

	rec := g.local("a", "DELETE", "/api/stations/"+id("b"))

	if rec.Code/100 == 2 {
		t.Errorf("removal with a failing cleanup: %d, want an error", rec.Code)
	}
	g.wantListed("a", "after the cleanup failed", "b", "c")
	fail = nil
	g.remove("a", "b")
	g.settle()
	g.wantSameGroup("once the cleanup works", []string{"a", "c"}, "a", "c")
	for _, k := range []string{"a", "c"} {
		if len(ran[k]) == 0 || slices.Contains(ran[k], false) {
			t.Errorf("cleanup on %s ran with b still paired = %v, want every run true and at least one", k, ran[k])
		}
	}
}

// failWrites makes every write of the file at path fail until the returned func runs.
func failWrites(t *testing.T, path string) func() {
	t.Helper()
	held, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if held != nil {
			if err := os.WriteFile(path, held, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

var removalFiles = []string{"stations.json", "station-changes.json", "station-links.json", "station-home.json", "station-recents.json"}

func setUpToRemoveB(t *testing.T) *group {
	t.Helper()
	g := joinedGroup(t, "a", "b", "c")
	g.link("a", ref("a", "work"), ref("b", "work"), ref("c", "work"))
	g.setHome("a", "b")
	g.launchedOn("a", "b", "c")
	g.settle()
	return g
}

func (g *group) wantBRemoved(t *testing.T) {
	t.Helper()
	g.wantSameGroup("in the end", []string{"a", "c"}, "a", "c")
	g.wantRemovedBy("b", "a", "in the end")
	g.wantLinks("in the end", []string{"a", "c"}, []fleetRef{ref("a", "work"), ref("c", "work")})
	g.wantLinks("in the end on b", []string{"b"})
	for _, k := range everyone {
		if home, _ := g.mirror(k); home != "" {
			t.Errorf("station %s has home station %q, want none", k, home)
		}
	}
	g.wantRecent("in the end", []string{"a"}, "c")
}

func TestARemovalStoppedAtAnyWriteEndsTheSameAfterARestart(t *testing.T) {
	for _, file := range removalFiles {
		t.Run(file, func(t *testing.T) {
			g := setUpToRemoveB(t)
			restore := failWrites(t, filepath.Join(g.members["a"].home, file))
			g.local("a", "DELETE", "/api/stations/"+id("b"))
			restore()
			g.open("a")

			if slices.Contains(g.listed("a"), "b") {
				g.remove("a", "b")
			}
			g.ping("b")
			g.settle()

			g.wantBRemoved(t)
		})
	}
}

func TestAnAppliedRemovalStoppedAtAnyWriteEndsTheSameAfterARestart(t *testing.T) {
	for _, file := range removalFiles {
		t.Run(file, func(t *testing.T) {
			g := setUpToRemoveB(t)
			restore := failWrites(t, filepath.Join(g.members["c"].home, file))
			g.remove("a", "b")
			g.later("a")
			restore()
			g.open("c")

			g.ping("b")
			g.settle()

			g.wantBRemoved(t)
		})
	}
}

func TestARemovedStationStoppedWhileClearingFinishesAtTheNextStart(t *testing.T) {
	for _, file := range removalFiles {
		t.Run(file, func(t *testing.T) {
			g := setUpToRemoveB(t)
			g.offlineDuring([]string{"b"}, func() {
				g.remove("a", "b")
				g.settle()
			})
			// Queued first, so that the failing write can be the queue's own.
			g.ping("b")
			restore := failWrites(t, filepath.Join(g.members["b"].home, file))
			g.later("b")
			restore()
			g.open("b")
			// Still listing anyone means the first file the clear writes was the one that failed.
			if len(g.listed("b")) > 0 {
				g.ping("b")
			}
			g.settle()

			g.wantBRemoved(t)
		})
	}
}
