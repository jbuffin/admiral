package auth_test

// Membership changes spreading between the stations of a group, over a fake tailnet in one process.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
)

const (
	firstWait   = time.Minute
	longestWait = 4 * time.Minute
	testKind    = "test-change"
)

type request struct {
	from, method, path, authorization, body string
	status                                  int
}

type member struct {
	key, id, ip, home string
	node              auth.TailnetNode

	mu       sync.Mutex
	a        *auth.Auth
	h        http.Handler
	offline  bool
	status   int // answered instead of Admiral, as tailscale serve does when nothing listens
	loseNext int // requests Admiral handles whose answer never arrives
	received []request
	applied  []string // "sender:payload"
	extra    []auth.Option
	allows   []string // the Tailscale logins this station lets in

	mirror    string   // the home station in this station's config file
	unnamed   bool     // its version answer names no station, as if the adding side never learned its name
	mirrorErr error    // what writing it returns
	wrote     []string // every write of it tried
}

// group is stations paired with each other; each request between two crosses the receiver's real middleware.
type group struct {
	t       *testing.T
	clk     *clock
	whois   *tailnet
	srv     *httptest.Server
	homes   string
	members map[string]*member
}

func peerToken(holder, issuer string) string { return "fake-token-" + holder + "-calls-" + issuer }

func newGroup(t *testing.T, keys ...string) *group {
	t.Helper()
	g := &group{t: t, clk: &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)},
		whois: &tailnet{nodes: map[string]auth.TailnetNode{}}, members: map[string]*member{}}
	// Taken before the server's cleanup, so Close waits for handlers still writing before any home is removed.
	g.homes = t.TempDir()
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	for _, k := range keys {
		g.join(k, alice)
	}
	for _, k := range keys {
		for _, other := range keys {
			if k != other {
				g.pair(k, other)
			}
		}
	}
	return g
}

// join starts station k on the tailnet under login, paired with nothing.
func (g *group) join(k, login string) {
	g.t.Helper()
	i := len(g.members)
	home, err := os.MkdirTemp(g.homes, k)
	if err != nil {
		g.t.Fatal(err)
	}
	m := &member{key: k, id: strings.Repeat(k, 32), ip: "100.64.1." + string(rune('1'+i)), home: home, allows: []string{alice},
		node: auth.TailnetNode{StableID: "nStation-" + k, Name: "station-" + k + ".tailnet.ts.net", Login: login}}
	g.members[k] = m
	g.whois.set(m.ip, m.node)
	g.open(k)
}

// peers is what tailscale status on station k lists.
func (g *group) peers(k string) []auth.TailnetPeer {
	var out []auth.TailnetPeer
	for other, m := range g.members {
		if other != k {
			out = append(out, auth.TailnetPeer{DNSName: m.node.Name, HostName: "host-" + other, IPs: []string{m.ip}, Online: true})
		}
	}
	return out
}

// pair records other on station k.
func (g *group) pair(k, other string) {
	g.t.Helper()
	o := g.members[other]
	err := g.auth(k).AddStation(auth.NewStation{Station: station.Identity{ID: o.id, Name: "Station " + other}, Node: o.node,
		Token: peerToken(other, k), PeerToken: peerToken(k, other)})
	if err != nil {
		g.t.Fatalf("AddStation: %v", err)
	}
}

// open starts station k, or restarts it on the same home.
func (g *group) open(k string) {
	g.t.Helper()
	m := g.members[k]
	options := append([]auth.Option{auth.WithClock(g.clk.Now),
		auth.WithRemote(func() (bool, []string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return true, slices.Clone(m.allows)
		}),
		auth.WithPeers(func(context.Context) ([]auth.TailnetPeer, error) { return g.peers(k), nil }),
		auth.WithAPIVersions([]int{1}),
		auth.WithSummary(func() auth.Summary {
			return auth.Summary{Fleets: []auth.FleetSummary{{Key: "home", Name: "Home"}, {Key: "work", Name: "Work"}}}
		}),
		auth.WithStation(station.Identity{ID: m.id, Name: "Station " + k}), auth.WithWhois(g.whois.whois),
		auth.WithHomeMirror(func() string {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.mirror
		}, func(id string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.wrote = append(m.wrote, id)
			if m.mirrorErr == nil {
				m.mirror = id
			}
			return m.mirrorErr
		}),
		auth.WithConfigView(func() any {
			m.mu.Lock()
			defer m.mu.Unlock()
			return map[string]string{"config_of": k, "home_station": m.mirror}
		}),
		auth.WithBackoff(firstWait, longestWait), auth.WithBaseURL(func() string { return "http://192.168.1.10:7420" }),
		auth.WithPeerURL(func(dns string) string { return g.srv.URL + "/from/" + k + "/to/" + dns })}, m.extra...)
	a, err := auth.New(m.home, "7420", options...)
	if err != nil {
		g.t.Fatalf("auth.New: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	// The server answers the version route itself.
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) {
		answer := map[string]any{"api_versions": []int{1}, "capabilities": []string{"stations", "station-groups"}}
		m.mu.Lock()
		unnamed := m.unnamed
		m.mu.Unlock()
		if !unnamed {
			answer["station"] = a.Self()
		}
		_ = json.NewEncoder(w).Encode(answer)
	})
	// As the server does: the guard sees /api/v1, the routes do not.
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/"); ok {
			r = r.Clone(r.Context())
			r.URL.Path, r.URL.RawPath = "/api/"+rest, ""
		}
		mux.ServeHTTP(w, r)
	}))
	a.HandleChange(testKind, g.record(k))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.a, m.h = a, h
}

func (g *group) record(k string) auth.ApplyChange {
	m := g.members[k]
	return func(_ context.Context, from string, payload json.RawMessage) error {
		var s string
		if err := json.Unmarshal(payload, &s); err != nil {
			return err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.applied = append(m.applied, g.keyOf(from)+":"+s)
		return nil
	}
}

func (g *group) keyOf(id string) string {
	for k, m := range g.members {
		if m.id == id {
			return k
		}
	}
	return "unknown " + id
}

func (g *group) serve(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(r.URL.Path, "/", 6) // "", "from", sender, "to", dns, rest
	var from, to *member
	if len(parts) == 6 {
		from = g.members[parts[2]]
		for _, m := range g.members {
			if m.node.Name == parts[4] {
				to = m
			}
		}
	}
	if from == nil || to == nil {
		g.t.Errorf("request to an unknown station: %s", r.URL.Path)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	body, _ := io.ReadAll(r.Body)
	// With the caller's context, so a handler sees it hang up.
	in := httptest.NewRequest(r.Method, "/"+parts[5], bytes.NewReader(body)).WithContext(r.Context())
	in.Header = r.Header.Clone()
	in.Header.Set("Tailscale-User-Login", from.node.Login)
	in.Header.Set("X-Forwarded-For", from.ip)
	in.RemoteAddr, in.Host = loopback, tsHost
	got := request{from: from.key, method: r.Method, path: in.URL.Path, authorization: r.Header.Get("Authorization"), body: string(body)}

	to.mu.Lock()
	h, offline, status, lose := to.h, to.offline, to.status, to.loseNext > 0
	if !offline && status == 0 && lose {
		to.loseNext--
	}
	to.mu.Unlock()
	rec := httptest.NewRecorder()
	switch {
	case offline:
	case status != 0:
		rec.WriteHeader(status)
	default:
		h.ServeHTTP(rec, in)
		got.status = rec.Code
	}
	to.mu.Lock()
	to.received = append(to.received, got)
	to.mu.Unlock()
	if offline || lose {
		panic(http.ErrAbortHandler)
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func (g *group) auth(k string) *auth.Auth {
	m := g.members[k]
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.a
}

func (g *group) set(k string, change func(*member)) {
	m := g.members[k]
	m.mu.Lock()
	defer m.mu.Unlock()
	change(m)
}

func (g *group) offline(k string, off bool) { g.set(k, func(m *member) { m.offline = off }) }

func (g *group) applied(k string) []string {
	var out []string
	g.set(k, func(m *member) { out = slices.Clone(m.applied) })
	return out
}

func (g *group) wantApplied(k, when string, want ...string) {
	g.t.Helper()
	if got := g.applied(k); !slices.Equal(got, want) {
		g.t.Errorf("%s, station %s applied %q, want %q", when, k, got, want)
	}
}

func (g *group) received(k string) []request {
	var out []request
	g.set(k, func(m *member) { out = slices.Clone(m.received) })
	return out
}

func (g *group) send(from, to, payload string) {
	g.t.Helper()
	if err := g.auth(from).SendChange(g.members[to].id, testKind, payload); err != nil {
		g.t.Fatalf("SendChange %s to %s: %v", from, to, err)
	}
}

func (g *group) spread(from, payload string) {
	g.t.Helper()
	if err := g.auth(from).Spread(testKind, payload); err != nil {
		g.t.Fatalf("Spread from %s: %v", from, err)
	}
}

func (g *group) deliver(k string) {
	g.t.Helper()
	g.auth(k).DeliverDue(g.t.Context())
}

// later passes the longest wait and runs a pass.
func (g *group) later(k string) {
	g.t.Helper()
	g.clk.advance(longestWait)
	g.deliver(k)
}

// local is a request from station k's own computer.
func (g *group) local(k, method, target string, body ...string) *httptest.ResponseRecorder {
	m := g.members[k]
	m.mu.Lock()
	h := m.h
	m.mu.Unlock()
	r := httptest.NewRequest(method, target, strings.NewReader(strings.Join(body, "")))
	if len(body) > 0 {
		r.Header.Set("Content-Type", "application/json")
	}
	r.RemoteAddr, r.Host = loopback, "127.0.0.1:7420"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, known(r))
	return rec
}

// call is any authenticated request from one station to another.
func (g *group) call(from, to string) {
	g.t.Helper()
	req, err := http.NewRequestWithContext(g.t.Context(), http.MethodGet, g.srv.URL+"/from/"+from+"/to/"+g.members[to].node.Name+"/api/v1/stations", nil)
	if err != nil {
		g.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+peerToken(from, to))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatalf("%s calls %s: %v", from, to, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		g.t.Fatalf("%s calls %s: %d", from, to, resp.StatusCode)
	}
}

func TestSpreadChangeReachesEveryStation(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.spread("a", "renamed")
	g.deliver("a")
	g.wantApplied("b", "after one pass", "a:renamed")
	g.wantApplied("c", "after one pass", "a:renamed")
	g.wantApplied("a", "after one pass")
	for _, k := range []string{"b", "c"} {
		got := g.received(k)
		if len(got) != 1 || got[0].authorization != "Bearer "+peerToken("a", k) {
			t.Errorf("station %s received %+v, want one request with the token it minted for a", k, got)
		}
	}
	g.later("a")
	g.wantApplied("b", "after a later pass", "a:renamed")
	if n := len(g.received("b")); n != 1 {
		t.Errorf("a delivered change was sent %d times", n)
	}
}

func TestSpreadSendChangeGoesToThatStationOnly(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.send("a", "b", "for-b")
	g.send("a", "c", "for-c")
	g.deliver("a")
	g.wantApplied("b", "after one pass", "a:for-b")
	g.wantApplied("c", "after one pass", "a:for-c")
	if err := g.auth("a").SendChange(strings.Repeat("e", 32), testKind, "x"); err == nil {
		t.Error("queued a change for a station that has no record")
	}
}

func TestSpreadOfflineStationCatchesUp(t *testing.T) {
	for name, down := range map[string]func(*member, bool){
		"no connection": func(m *member, v bool) { m.offline = v },
		"a 502 answers": func(m *member, v bool) { m.status = map[bool]int{true: http.StatusBadGateway}[v] },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, "a", "b", "c")
			g.set("b", func(m *member) { down(m, true) })
			g.spread("a", "one")
			g.deliver("a")
			g.wantApplied("c", "with b offline", "a:one")
			g.wantApplied("b", "while offline")
			g.set("b", func(m *member) { down(m, false) })
			g.later("a")
			g.wantApplied("b", "once back", "a:one")
			g.wantApplied("c", "once b is back", "a:one")
		})
	}
}

func TestSpreadBacksOffAnOfflineStation(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.offline("b", true)
	g.send("a", "b", "one")
	attempts := func(want int, when string) {
		t.Helper()
		g.deliver("a")
		if n := len(g.received("b")); n != want {
			t.Fatalf("%s: %d attempts, want %d", when, n, want)
		}
	}
	attempts(1, "the first pass")
	attempts(1, "at once again")
	g.clk.advance(firstWait - time.Second)
	attempts(1, "a second before the first wait ends")
	g.clk.advance(time.Second)
	attempts(2, "when the first wait ends")
	for i := range 6 {
		g.clk.advance(longestWait)
		attempts(3+i, "after the longest wait")
	}
}

func TestSpreadRetriesAStationAsSoonAsItIsHeardFrom(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.offline("b", true)
	g.send("a", "b", "one")
	g.deliver("a")
	g.offline("b", false)
	g.deliver("a")
	g.wantApplied("b", "before the wait ends")
	g.call("b", "a")
	g.deliver("a")
	g.wantApplied("b", "once a has heard from b", "a:one")
	// A second contact within the hour does not move last-seen, and must retry all the same.
	g.offline("b", true)
	g.send("a", "b", "two")
	g.deliver("a")
	g.offline("b", false)
	g.call("b", "a")
	g.deliver("a")
	g.wantApplied("b", "heard from again", "a:one", "a:two")
}

func TestSpreadQueueSurvivesARestartOfTheSender(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.offline("b", true)
	g.send("a", "b", "one")
	g.deliver("a")
	g.open("a")
	g.offline("b", false)
	g.later("a")
	g.wantApplied("b", "after a restarted", "a:one")
}

func TestSpreadAppliesOnceWhenTheAnswerIsLost(t *testing.T) {
	for name, restart := range map[string]string{"no restart": "", "receiver restarts": "b", "sender restarts": "a"} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, "a", "b")
			g.set("b", func(m *member) { m.loseNext = 1 })
			g.send("a", "b", "one")
			g.deliver("a")
			g.wantApplied("b", "after the first send", "a:one")
			if restart != "" {
				g.open(restart)
			}
			g.send("a", "b", "two")
			g.later("a")
			g.wantApplied("b", "after the redelivery", "a:one", "a:two")
			if n := len(g.received("b")); n < 3 {
				t.Errorf("b received %d requests, want the first change twice and then the second", n)
			}
		})
	}
}

func TestSpreadNumberingSurvivesADeliveredQueueAndARestart(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("a", "b", "one")
	g.deliver("a")
	g.open("a")
	g.send("a", "b", "two")
	g.deliver("a")
	g.wantApplied("b", "after a restart with an empty queue", "a:one", "a:two")
}

func TestSpreadDeliversEachSendersChangesInOrder(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	g.offline("b", true)
	for _, s := range []string{"1", "2", "3"} {
		g.send("a", "b", s)
	}
	g.send("c", "b", "1")
	g.deliver("a")
	g.offline("b", false)
	g.deliver("c")
	g.later("a")
	g.wantApplied("b", "once back", "c:1", "a:1", "a:2", "a:3")
}

func TestSpreadAFailedApplyHoldsTheLaterChanges(t *testing.T) {
	g := newGroup(t, "a", "b")
	record, failed := g.record("b"), false
	g.auth("b").HandleChange(testKind, func(ctx context.Context, from string, p json.RawMessage) error {
		if !failed {
			failed = true
			return errors.New("disk full")
		}
		return record(ctx, from, p)
	})
	g.send("a", "b", "one")
	g.send("a", "b", "two")
	g.deliver("a")
	g.wantApplied("b", "after the failed apply")
	g.later("a")
	g.wantApplied("b", "after the retry", "a:one", "a:two")
}

func TestSpreadKeepsAnUnknownKindWithoutRetryingIt(t *testing.T) {
	const newKind = "test-newer-kind"
	g := newGroup(t, "a", "b", "c")
	if err := g.auth("a").SendChange(g.members["b"].id, newKind, "new"); err != nil {
		t.Fatal(err)
	}
	g.send("a", "b", "after")
	g.send("a", "c", "unaffected")
	g.deliver("a")
	if got := g.received("b"); len(got) != 1 || got[0].status != http.StatusUnprocessableEntity {
		t.Fatalf("b received %+v, want one request answered 422", got)
	}
	g.wantApplied("c", "with b on another version", "a:unaffected")
	g.later("a")
	g.later("a")
	if n := len(g.received("b")); n != 1 {
		t.Errorf("the unknown kind was sent %d times, want no retry on the backoff", n)
	}
	g.wantApplied("b", "behind the unknown kind")

	// b is updated and calls a again; a keeps running, so only the call can release its queue.
	g.open("b")
	record := g.record("b")
	g.auth("b").HandleChange(newKind, record)
	g.call("b", "a")
	g.later("a")
	g.wantApplied("b", "once b knows the kind", "a:new", "a:after")
}

func TestSpreadAnApplyMaySendChanges(t *testing.T) {
	g := newGroup(t, "a", "b")
	b, record := g.auth("b"), g.record("b")
	b.HandleChange(testKind, func(ctx context.Context, from string, p json.RawMessage) error {
		if err := b.SendChange(from, testKind, "answer"); err != nil {
			return err
		}
		if err := b.Spread(testKind, "news"); err != nil {
			return err
		}
		return record(ctx, from, p)
	})
	g.send("a", "b", "ask")
	g.deliver("a")
	g.wantApplied("b", "after the pass", "a:ask")
	g.deliver("b")
	g.wantApplied("a", "after b's pass", "b:answer", "b:news")
}

func TestSpreadTakesChangesOnlyFromAStation(t *testing.T) {
	g := newGroup(t, "a", "b")
	// What a really sends, caught while b is offline, so b has not applied it.
	g.offline("b", true)
	g.send("a", "b", "one")
	g.deliver("a")
	got := g.received("b")
	if len(got) != 1 {
		t.Fatalf("a sent %d requests, want one to replay", len(got))
	}
	change := got[0]

	m := g.members["b"]
	rc := &remoteCfg{}
	device := (&rig{t: t, home: m.home, clk: g.clk, a: g.auth("b"), h: m.h, remote: rc}).pairLAN()
	for _, c := range []struct {
		name string
		from req
		want int
	}{
		{"a paired device", lanReq(bearer(device)), http.StatusForbidden},
		{"b's own computer", req{remote: loopback, host: "127.0.0.1:7420", hdr: map[string]string{}}, http.StatusForbidden},
		{"a stranger", lanReq(map[string]string{}), http.StatusUnauthorized},
		{"a's token from another node", req{remote: loopback, host: tsHost, hdr: map[string]string{
			"Authorization": change.authorization, "Tailscale-User-Login": alice, "X-Forwarded-For": "100.64.9.9"}}, http.StatusUnauthorized},
		{"a's token on a WebSocket", req{remote: loopback, host: tsHost, hdr: map[string]string{
			"Authorization": change.authorization, "Tailscale-User-Login": alice, "X-Forwarded-For": g.members["a"].ip,
			"Connection": "Upgrade", "Upgrade": "websocket"}}, http.StatusUnauthorized},
	} {
		r := c.from
		r.method, r.target, r.body = change.method, strings.Replace(change.path, "/api/v1/", "/api/", 1), change.body
		r.hdr["Content-Type"] = "application/json"
		rec := (&rig{t: t, h: m.h}).do(r)
		if rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	g.wantApplied("b", "after every refusal")
	g.offline("b", false)
	g.later("a")
	g.wantApplied("b", "from a itself", "a:one")
}

func TestSpreadQueueIsPrivateAndGoesWithTheRecord(t *testing.T) {
	const secret = "fake-token-for-b-only"
	g := newGroup(t, "a", "b", "c")
	g.offline("b", true)
	g.offline("c", true)
	g.send("a", "b", secret)
	g.send("a", "c", "for-c")
	g.deliver("a")
	home := g.members["a"].home
	held := filesHolding(t, home, secret)
	if len(held) == 0 {
		t.Fatal("the queued change is not on disk")
	}
	for p, mode := range held {
		if testexe.ModeBits() && mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", p, mode)
		}
	}
	if rec := g.local("a", "GET", "/api/stations"); strings.Contains(rec.Body.String(), secret) {
		t.Errorf("GET /api/stations serves a queued change: %s", rec.Body)
	}
	if rec := g.local("a", "DELETE", "/api/stations/"+g.members["b"].id); rec.Code != http.StatusNoContent {
		t.Fatalf("remove b: %d %s", rec.Code, rec.Body)
	}
	if got := filesHolding(t, home, secret); len(got) != 0 {
		t.Errorf("the removed station's queue is still on disk: %v", got)
	}
	g.pair("a", "b")
	g.offline("b", false)
	g.offline("c", false)
	g.later("a")
	g.wantApplied("b", "paired again")
	g.wantApplied("c", "when b was removed", "a:for-c")
}

func TestSpreadAfterPairingAgainIsNotTakenForARepeat(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("a", "b", "one")
	g.deliver("a")
	if rec := g.local("a", "DELETE", "/api/stations/"+g.members["b"].id); rec.Code != http.StatusNoContent {
		t.Fatalf("remove b: %d %s", rec.Code, rec.Body)
	}
	// Pairing replaces the record on both sides.
	g.pair("a", "b")
	g.pair("b", "a")
	g.send("a", "b", "two")
	g.deliver("a")
	g.wantApplied("b", "after pairing again", "a:one", "a:two")
}

func TestSpreadRunSpreaderDeliversWithoutBeingAsked(t *testing.T) {
	g := newGroup(t, "a", "b")
	got := make(chan string, 1)
	g.auth("b").HandleChange(testKind, func(_ context.Context, _ string, p json.RawMessage) error {
		got <- string(p)
		return nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	a := g.auth("a")
	go func() {
		defer close(stopped)
		a.RunSpreader(ctx)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	g.send("a", "b", "one")
	select {
	case p := <-got:
		if p != `"one"` {
			t.Errorf("b received %s, want the payload sent", p)
		}
	case <-stopped:
		t.Fatal("RunSpreader returned while its context was live, with nothing delivered")
	}
}

func TestSpreadAHangingStationDoesNotHoldUpTheOthers(t *testing.T) {
	g := newGroup(t, "a", "b", "c")
	reached, release := make(chan struct{}), make(chan struct{})
	g.auth("b").HandleChange(testKind, func(context.Context, string, json.RawMessage) error {
		close(reached)
		<-release
		return nil
	})
	got := make(chan struct{})
	g.auth("c").HandleChange(testKind, func(context.Context, string, json.RawMessage) error {
		close(got)
		return nil
	})
	g.spread("a", "one")
	a := g.auth("a")
	passed := make(chan struct{})
	go func() {
		defer close(passed)
		a.DeliverDue(t.Context())
	}()
	<-reached
	<-got
	// A second pass leaves the call in flight alone.
	a.DeliverDue(t.Context())
	close(release)
	<-passed
	if n := len(g.received("b")); n != 1 {
		t.Errorf("b received %d requests, want 1", n)
	}
}

func TestSpreadStationsThatCannotApplyEachOtherStillBackOff(t *testing.T) {
	g := newGroup(t, "a", "b")
	for _, k := range []string{"a", "b"} {
		g.auth(k).HandleChange(testKind, func(context.Context, string, json.RawMessage) error { return errors.New("disk full") })
	}
	g.send("a", "b", "one")
	g.send("b", "a", "one")
	g.deliver("a")
	g.deliver("b")
	g.deliver("a")
	if n := len(g.received("b")); n != 1 {
		t.Errorf("a sent its change %d times before the wait ended, want 1", n)
	}
}

// repair replaces holder's record of other: held is the token holder calls with, minted the one it accepts.
func (g *group) repair(holder, other, held, minted string) {
	g.t.Helper()
	o := g.members[other]
	if err := g.auth(holder).AddStation(auth.NewStation{Station: station.Identity{ID: o.id, Name: "Station " + other}, Node: o.node,
		Token: minted, PeerToken: held}); err != nil {
		g.t.Fatalf("AddStation: %v", err)
	}
}

func TestSpreadSendsWithTheTokenHeldAtDelivery(t *testing.T) {
	const renewed = "fake-token-renewed"
	g := newGroup(t, "a", "b")
	g.send("a", "b", "one")
	g.repair("a", "b", renewed, peerToken("b", "a"))
	g.repair("b", "a", peerToken("b", "a"), renewed)
	g.deliver("a")
	g.wantApplied("b", "after one pass", "a:one")
	if got := g.received("b"); len(got) != 1 || got[0].authorization != "Bearer "+renewed {
		t.Errorf("b received %+v, want one request with the renewed token", got)
	}
}

func TestSpreadRetriesAStationThatRefusesTheToken(t *testing.T) {
	for name, status := range map[string]int{"b holds another token": 0, "403 answers": http.StatusForbidden} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, "a", "b")
			// With no status set, b has not yet recorded the token a holds.
			if status == 0 {
				g.repair("b", "a", peerToken("b", "a"), "fake-token-not-yet-applied")
			}
			g.set("b", func(m *member) { m.status = status })
			g.send("a", "b", "one")
			g.deliver("a")
			g.deliver("a")
			if got := g.received("b"); len(got) != 1 {
				t.Fatalf("b received %d requests before the wait ended, want 1", len(got))
			}
			g.set("b", func(m *member) { m.status = 0 })
			g.repair("b", "a", peerToken("b", "a"), peerToken("a", "b"))
			g.later("a")
			g.wantApplied("b", "once b takes the token", "a:one")
		})
	}
}

func TestSpreadDeliversWhileReceiving(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("a", "b", "from-a")
	g.send("b", "a", "from-b")
	var wg sync.WaitGroup
	for _, k := range []string{"a", "b"} {
		a := g.auth(k)
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.DeliverDue(t.Context())
		}()
	}
	wg.Wait()
	g.wantApplied("a", "after both passes", "b:from-b")
	g.wantApplied("b", "after both passes", "a:from-a")
}

func TestSpreadAddingTheSameRecordAgainDropsNothing(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("b", "a", "one")
	g.send("b", "a", "two")
	g.deliver("b")
	g.pair("b", "a")
	g.send("b", "a", "three")
	g.deliver("b")
	g.wantApplied("a", "after b added a's record again", "b:one", "b:two", "b:three")
}

func TestSpreadAReplayedApplyThatAddsARecordDropsNothing(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("b", "a", "one")
	g.deliver("b")
	record, failed := g.record("b"), false
	g.auth("b").HandleChange(testKind, func(ctx context.Context, from string, p json.RawMessage) error {
		g.pair("b", "a")
		if !failed {
			failed = true
			return errors.New("stopped before recording")
		}
		return record(ctx, from, p)
	})
	g.send("a", "b", "join")
	g.deliver("a")
	g.later("a")
	g.wantApplied("b", "after the replay", "a:join")
	g.send("b", "a", "two")
	g.deliver("b")
	g.wantApplied("a", "after b added a's record twice", "b:one", "b:two")
}

func TestSpreadAStationRemovedAndAddedOnOneSideIsNotTakenForARepeat(t *testing.T) {
	g := newGroup(t, "a", "b")
	g.send("a", "b", "one")
	g.deliver("a")
	if rec := g.local("a", "DELETE", "/api/stations/"+g.members["b"].id); rec.Code != http.StatusNoContent {
		t.Fatalf("remove b: %d %s", rec.Code, rec.Body)
	}
	g.pair("a", "b")
	g.send("a", "b", "two")
	g.deliver("a")
	g.wantApplied("b", "after a alone added the record again", "a:one", "a:two")
}

func TestSpreadAppliesOnceWhenOneChangeArrivesTwiceAtOnce(t *testing.T) {
	g := newGroup(t, "a", "b")
	// What a really sends, caught while b is offline.
	g.offline("b", true)
	g.send("a", "b", "one")
	g.deliver("a")
	change := g.received("b")[0]
	h := g.members["b"].h
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(change.method, strings.Replace(change.path, "/api/v1/", "/api/", 1), strings.NewReader(change.body))
			r.RemoteAddr, r.Host = loopback, tsHost
			r.Header.Set("Authorization", change.authorization)
			r.Header.Set("Tailscale-User-Login", alice)
			r.Header.Set("X-Forwarded-For", g.members["a"].ip)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			codes[i] = rec.Code
		}()
	}
	wg.Wait()
	if !slices.Equal(codes, []int{http.StatusNoContent, http.StatusNoContent}) {
		t.Errorf("answered %v, want 204 twice", codes)
	}
	g.wantApplied("b", "after both", "a:one")
}

func TestSpreadRefusesAChangeTooLargeToDeliver(t *testing.T) {
	g := newGroup(t, "a", "b")
	if err := g.auth("a").Spread(testKind, strings.Repeat("x", 1<<20)); err == nil {
		t.Error("queued a change no station can take")
	}
	g.send("a", "b", "one")
	g.deliver("a")
	g.wantApplied("b", "after the refusal", "a:one")
}

func TestSpreadDropsTheQueueOfARecordThatIsGoneWhenLoading(t *testing.T) {
	const secret = "fake-token-for-b-only"
	g := newGroup(t, "a", "b")
	g.send("a", "b", secret)
	home := g.members["a"].home
	if err := os.WriteFile(filepath.Join(home, "stations.json"), []byte(`{"stations":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	g.open("a")
	if got := filesHolding(t, home, secret); len(got) != 0 {
		t.Errorf("the queue of a station with no record is still on disk: %v", got)
	}
}
