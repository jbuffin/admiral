package auth_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/station"
)

// Station pairing on the Mac that shows the code: the redeem, what its token opens, and the station records.

const stationAID = "fedcba9876543210fedcba9876543210"

// stationBIP is the X-Forwarded-For address tailReq sends.
const stationBIP = "100.64.0.9"

var nodeB = auth.TailnetNode{StableID: "nStationB", Name: "station-b.tailnet.ts.net", Login: alice}

// tailnet stands in for tailscale whois.
type tailnet struct {
	mu    sync.Mutex
	nodes map[string]auth.TailnetNode
	err   error
	// during, when set, runs inside each whois, before the answer.
	during func()
}

func (n *tailnet) whois(_ context.Context, ip string) (auth.TailnetNode, error) {
	n.mu.Lock()
	during := n.during
	n.mu.Unlock()
	if during != nil {
		during()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.err != nil {
		return auth.TailnetNode{}, n.err
	}
	node, ok := n.nodes[ip]
	if !ok {
		return auth.TailnetNode{}, errors.New("peer not found")
	}
	return node, nil
}

func (n *tailnet) set(ip string, node auth.TailnetNode) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nodes[ip] = node
}

func (n *tailnet) fail(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.err = err
}

// openStationRig is openRig with an identity and a whois; its next handler says who the request was taken for.
func openStationRig(t *testing.T, home string, clk *clock, net *tailnet) *rig {
	t.Helper()
	rc := &remoteCfg{}
	a, err := auth.New(home, "7420", auth.WithClock(clk.Now), auth.WithRemote(rc.get),
		auth.WithStation(station.Identity{ID: stationAID, Name: "Station A"}), auth.WithWhois(net.whois))
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		sid, _ := auth.StationID(r)
		did, _ := auth.DeviceID(r)
		_, _ = w.Write([]byte("station=" + sid + " device=" + did))
	})
	g := &rig{t: t, home: home, clk: clk, a: a, h: a.Middleware(mux), remote: rc}
	g.allow(alice, bob)
	return g
}

func newStationRig(t *testing.T) (*rig, *tailnet) {
	t.Helper()
	net := &tailnet{nodes: map[string]auth.TailnetNode{stationBIP: nodeB}}
	return openStationRig(t, t.TempDir(), &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}, net), net
}

type stationPairResult struct {
	Token   string
	Station struct{ ID, Name string }
}

// pairStation redeems a fresh code as station B and returns the token this Admiral minted for it.
func (g *rig) pairStation() string {
	g.t.Helper()
	rec := g.stationPair(tailReq(alice), g.mint(), fakeTokenStationB)
	var out stationPairResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Token == "" {
		g.t.Fatalf("pair a station: %d %s", rec.Code, rec.Body)
	}
	return out.Token
}

// asStation sends token from the address xff under login.
func (g *rig) asStation(method, target, token, login, xff string) *httptest.ResponseRecorder {
	g.t.Helper()
	r := tailReq(login)
	r.method, r.target = method, target
	r.hdr["Authorization"] = "Bearer " + token
	r.hdr["X-Forwarded-For"] = xff
	return g.do(r)
}

func (g *rig) stationStatus(token string) int {
	g.t.Helper()
	return g.asStation("GET", "/x", token, alice, stationBIP).Code
}

type stationList struct {
	Self     struct{ ID, Name string }
	Stations []struct {
		ID, Name, Login, Node string
		PairedAt, LastSeen    time.Time
	}
}

func (g *rig) stations() (stationList, string) {
	g.t.Helper()
	rec := g.local("GET", "/api/stations", "")
	var out stationList
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		g.t.Fatalf("GET /api/stations: %d %s", rec.Code, rec.Body)
	}
	return out, rec.Body.String()
}

func sha256Of(s string) (out struct{ hex, base64 string }) {
	sum := sha256.Sum256([]byte(s))
	out.hex, out.base64 = hex.EncodeToString(sum[:]), base64.RawStdEncoding.EncodeToString(sum[:])
	return out
}

// filesHolding returns the mode of every file under home whose content has s.
func filesHolding(t *testing.T, home, s string) map[string]fs.FileMode {
	t.Helper()
	found := map[string]fs.FileMode{}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if strings.Contains(string(b), s) {
			found[p] = info.Mode().Perm()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestStationPairTradesTokensForOneCode(t *testing.T) {
	g, _ := newStationRig(t)
	code := g.mint()
	rec := g.stationPair(tailReq(alice), code, fakeTokenStationB)
	var out stationPairResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("station pair: %d %s", rec.Code, rec.Body)
	}
	if out.Station.ID != stationAID || out.Station.Name != "Station A" || out.Token == "" || out.Token == fakeTokenStationB {
		t.Errorf("response %s, want this station's identity and a token minted for the caller", rec.Body)
	}
	if got := g.asStation("GET", "/x", out.Token, alice, stationBIP); got.Code != 200 || got.Body.String() != "station="+stationBID+" device=" {
		t.Errorf("a request with the station token: %d %q, want station %s and no device", got.Code, got.Body, stationBID)
	}
	if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("the code a station redeemed, redeemed again: %d, want 400", rec.Code)
	}
	if rec := g.stationPair(tailReq(alice), "AAAA-AAAA", fakeTokenStationB); rec.Code != http.StatusBadRequest {
		t.Errorf("station pair with a wrong code: %d, want 400", rec.Code)
	}
}

func TestStationTokenWorksOnlyFromItsTailnetNodeAndLogin(t *testing.T) {
	g, net := newStationRig(t)
	token := g.pairStation()
	refused := func(why, login, xff string) {
		t.Helper()
		for _, path := range []string{"/x", "/api/version"} {
			if rec := g.asStation("GET", path, token, login, xff); rec.Code != 401 {
				t.Errorf("%s, GET %s: %d, want 401", why, path, rec.Code)
			}
		}
	}
	if c := g.stationStatus(token); c != 200 {
		t.Fatalf("from its own node and login: %d, want 200", c)
	}

	phone := auth.TailnetNode{StableID: "nPhone", Name: nodeB.Name, Login: alice}
	net.set("100.64.0.77", phone)
	refused("from another tailnet node of the same login", alice, "100.64.0.77")
	refused("from an address whois does not know", alice, "100.64.0.99")
	refused("under another allowed login", bob, stationBIP)

	tagged := nodeB
	tagged.Tags = []string{"tag:server"}
	net.set(stationBIP, tagged)
	refused("once its node is tagged", alice, stationBIP)
	net.set(stationBIP, nodeB)

	net.fail(errors.New("whois timed out"))
	refused("when whois fails", alice, stationBIP)
	net.fail(nil)

	if c := g.lanStatus(token); c != 401 {
		t.Errorf("over the LAN: %d, want 401", c)
	}
	if rec := g.do(proxiedNoLogin(token)); rec.Code != 401 {
		t.Errorf("proxied with no login: %d, want 401", rec.Code)
	}
	// The Local route passes any request, so a station token names nobody there.
	if rec := g.do(req{target: "/x", remote: loopback, host: "127.0.0.1:7420", hdr: bearer(token)}); rec.Body.String() != "station= device=" {
		t.Errorf("on the Local route: %q, want no station", rec.Body)
	}
	g.setMode(false)
	refused("with the mode off", alice, stationBIP)
	g.allow(bob)
	refused("once its login leaves the allowlist", alice, stationBIP)
	g.allow(alice)
	if c := g.stationStatus(token); c != 200 {
		t.Errorf("after all that, from its own node again: %d, want 200", c)
	}
}

// A second address, in the value or in a repeated header, could be one the caller wrote.
func TestStationNeedsExactlyOneForwardedAddress(t *testing.T) {
	forwarded := map[string][]string{
		"its address first of two":  {stationBIP + ", 100.64.0.77"},
		"its address second of two": {"100.64.0.77, " + stationBIP},
		"a repeated header":         {stationBIP, "100.64.0.77"},
	}
	for name, values := range forwarded {
		t.Run(name, func(t *testing.T) {
			g, _ := newStationRig(t)
			token := g.pairStation()
			code := g.mint()
			send := func(method, target string, hdr map[string]string, body string) int {
				r := httptest.NewRequest(method, target, strings.NewReader(body))
				r.RemoteAddr, r.Host = loopback, tsHost
				r.Header.Set("Tailscale-User-Login", alice)
				for k, v := range hdr {
					r.Header.Set(k, v)
				}
				r.Header["X-Forwarded-For"] = values
				rec := httptest.NewRecorder()
				g.h.ServeHTTP(rec, r)
				return rec.Code
			}
			if c := send("GET", "/x", bearer(token), ""); c != 401 {
				t.Errorf("a station token: %d, want 401", c)
			}
			body := `{"code":"` + code + `","station":{"id":"` + stationBID + `","name":"Station B"},"token":"` + fakeTokenStationB + `"}`
			if c := send("POST", "/api/v1/stations/pair", map[string]string{"Content-Type": "application/json"}, body); c != 403 {
				t.Errorf("station pairing: %d, want 403", c)
			}
			if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != 200 {
				t.Errorf("the refusal spent the code: redeeming it answered %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// bob is allowed, but whois says the node is alice's.
func TestStationPairRefusesALoginTheNodeDoesNotHave(t *testing.T) {
	g, _ := newStationRig(t)
	code := g.mint()
	if rec := g.stationPair(tailReq(bob), code, fakeTokenStationB); rec.Code != http.StatusForbidden || errorText(t, rec) == "" {
		t.Errorf("status %d %s, want a 403 with a reason", rec.Code, rec.Body)
	}
	if l, _ := g.stations(); len(l.Stations) != 0 {
		t.Errorf("a refused pairing left a station record: %+v", l.Stations)
	}
	if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != 200 {
		t.Errorf("the refusal spent the code: redeeming it answered %d %s", rec.Code, rec.Body)
	}
}

func TestStationPairRefusesThisStationsOwnID(t *testing.T) {
	g, _ := newStationRig(t)
	code := g.mint()
	r := tailReq(alice)
	r.method, r.target = "POST", "/api/v1/stations/pair"
	r.hdr["Content-Type"] = "application/json"
	r.body = `{"code":"` + code + `","station":{"id":"` + stationAID + `","name":"Station A"},"token":"` + fakeTokenStationB + `"}`
	if rec := g.do(r); rec.Code != http.StatusBadRequest || errorText(t, rec) == "" {
		t.Errorf("pairing under this station's ID: %d %s, want 400", rec.Code, rec.Body)
	}
	if l, _ := g.stations(); len(l.Stations) != 0 {
		t.Errorf("recorded itself: %+v", l.Stations)
	}
	if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != 200 {
		t.Errorf("the refusal spent the code: redeeming it answered %d %s", rec.Code, rec.Body)
	}
}

func TestStationPairRefusalsKeepTheCode(t *testing.T) {
	noAddress := tailReq(alice)
	delete(noAddress.hdr, "X-Forwarded-For")
	tagged := nodeB
	tagged.Tags = []string{"tag:server"}
	cases := []struct {
		name      string
		from      req
		peerToken string
		whois     func(*tailnet)
	}{
		{"a tagged node", tailReq(alice), fakeTokenStationB, func(n *tailnet) { n.set(stationBIP, tagged) }},
		{"an address whois does not know", tailReq(alice), fakeTokenStationB, func(n *tailnet) { delete(n.nodes, stationBIP) }},
		{"a failing whois", tailReq(alice), fakeTokenStationB, func(n *tailnet) { n.fail(errors.New("whois timed out")) }},
		{"no X-Forwarded-For", noAddress, fakeTokenStationB, nil},
		{"a login not on the list", tailReq("carol@example.com"), fakeTokenStationB, nil},
		{"this Mac itself", req{remote: loopback, host: "127.0.0.1:7420"}, fakeTokenStationB, nil},
		{"no token for this station", tailReq(alice), "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, net := newStationRig(t)
			if c.whois != nil {
				c.whois(net)
			}
			code := g.mint()
			rec := g.stationPair(c.from, code, c.peerToken)
			if rec.Code < 400 || rec.Code > 499 || rec.Code == 404 {
				t.Errorf("status %d %s, want a 4xx refusal", rec.Code, rec.Body)
			}
			if l, _ := g.stations(); len(l.Stations) != 0 {
				t.Errorf("a refused pairing left a station record: %+v", l.Stations)
			}
			if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != 200 {
				t.Errorf("the refusal spent the code: redeeming it answered %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestStationPairSharesTheWrongCodeLimit(t *testing.T) {
	g, _ := newStationRig(t)
	code := g.mint()
	for i := range 10 {
		if rec := g.stationPair(tailReq(alice), "AAAA-AAAA", fakeTokenStationB); rec.Code != http.StatusBadRequest {
			t.Fatalf("wrong code %d at the station route: %d %s, want 400", i+1, rec.Code, rec.Body)
		}
	}
	if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != http.StatusTooManyRequests {
		t.Errorf("device pairing after 10 wrong station codes: %d, want 429", rec.Code)
	}
	if rec := g.stationPair(tailReq(alice), code, fakeTokenStationB); rec.Code != http.StatusTooManyRequests {
		t.Errorf("station pairing after 10 wrong station codes: %d, want 429", rec.Code)
	}
}

func TestStationRecordsAreNotDevices(t *testing.T) {
	net := &tailnet{nodes: map[string]auth.TailnetNode{stationBIP: nodeB}}
	clk := &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	home := t.TempDir()
	g := openStationRig(t, home, clk, net)
	token := g.pairStation()

	if got := g.list(req{remote: loopback, host: "127.0.0.1:7420"}); len(got) != 0 {
		t.Errorf("GET /api/devices lists %+v, want no station", got)
	}
	if rec := g.local("DELETE", "/api/devices", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("sign out all devices: %d %s", rec.Code, rec.Body)
	}
	if c := g.stationStatus(token); c != 200 {
		t.Errorf("after Sign out all devices: %d, want 200", c)
	}

	// Devices drop after 90 idle days; stations do not.
	clk.advance(100 * 24 * time.Hour)
	g.list(req{remote: loopback, host: "127.0.0.1:7420"})
	restarted := openStationRig(t, home, clk, net)
	if l, _ := restarted.stations(); len(l.Stations) != 1 || l.Stations[0].ID != stationBID {
		t.Fatalf("after 100 idle days and a restart: %+v, want station B", l.Stations)
	}
	if c := restarted.stationStatus(token); c != 200 {
		t.Errorf("its token after 100 idle days and a restart: %d, want 200", c)
	}

	if got := filesHolding(t, home, token); len(got) != 0 {
		t.Errorf("the token minted for the other station is stored in the clear: %v", got)
	}
	held := filesHolding(t, home, fakeTokenStationB)
	if len(held) != 1 {
		t.Fatalf("the other station's token is held in %v, want one file", held)
	}
	for p, mode := range held {
		if testexe.ModeBits() && mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", p, mode)
		}
		if p == filepath.Join(home, "devices.json") {
			t.Errorf("the station record is in the device file")
		}
	}
}

func TestStationListShowsSelfAndPairedStationsWithoutSecrets(t *testing.T) {
	g, _ := newStationRig(t)
	empty, _ := g.stations()
	if empty.Self.ID != stationAID || empty.Self.Name != "Station A" || len(empty.Stations) != 0 {
		t.Errorf("before pairing: %+v, want self and no stations", empty)
	}
	pairedAt := g.clk.Now()
	token := g.pairStation()
	g.clk.advance(24 * time.Hour)
	if c := g.stationStatus(token); c != 200 {
		t.Fatalf("a day later: %d", c)
	}

	l, raw := g.stations()
	if len(l.Stations) != 1 {
		t.Fatalf("stations %s, want one", raw)
	}
	s := l.Stations[0]
	if s.ID != stationBID || s.Name != "Station B" || s.Login != alice || strings.TrimSuffix(s.Node, ".") != nodeB.Name {
		t.Errorf("station %+v, want B's identity, %s and node %s", s, alice, nodeB.Name)
	}
	if !s.PairedAt.Equal(pairedAt) || !s.LastSeen.Equal(g.clk.Now()) {
		t.Errorf("paired %s, last seen %s; want %s and %s", s.PairedAt, s.LastSeen, pairedAt, g.clk.Now())
	}
	// sha256 of the token, as hex and base64, is as secret as the token.
	sum := sha256Of(token)
	for _, secret := range []string{token, fakeTokenStationB, sum.hex, sum.base64} {
		if strings.Contains(raw, secret) {
			t.Errorf("GET /api/stations serves a token or its hash: %s", raw)
		}
	}
	if rec := g.do(req{target: "/api/stations", remote: lan, host: "192.168.1.10:7420"}); rec.Code != 401 {
		t.Errorf("GET /api/stations over the LAN with no token: %d, want 401", rec.Code)
	}
}

func TestRemovingAStationRefusesItsToken(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	if rec := g.do(req{method: "DELETE", target: "/api/stations/" + stationBID, remote: lan, host: "192.168.1.10:7420"}); rec.Code != 401 {
		t.Errorf("remove over the LAN with no token: %d, want 401", rec.Code)
	}
	if rec := g.local("DELETE", "/api/stations/"+strings.Repeat("e", 32), ""); rec.Code != 404 || errorText(t, rec) == "" {
		t.Errorf("remove a station that is not paired: %d %s, want 404", rec.Code, rec.Body)
	}
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s, want 204", rec.Code, rec.Body)
	}
	if c := g.stationStatus(token); c != 410 {
		t.Errorf("a removed station's token: %d, want 410", c)
	}
	if l, _ := g.stations(); len(l.Stations) != 0 {
		t.Errorf("still listed: %+v", l.Stations)
	}
	if got := filesHolding(t, g.home, fakeTokenStationB); len(got) != 0 {
		t.Errorf("the removed station's token is still on disk: %v", got)
	}
}

func TestStationCannotSubscribeToPush(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := tailReq(alice)
	r.method, r.target = "PUT", "/api/push/subscription"
	r.hdr["Authorization"] = "Bearer " + token
	r.hdr["Content-Type"] = "application/json"
	r.body = `{"endpoint":"https://push.example.com/s","keys":{"p256dh":"` + base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()) +
		`","auth":"` + base64.RawURLEncoding.EncodeToString(make([]byte, 16)) + `"}}`
	if rec := g.do(r); rec.Code != 401 {
		t.Errorf("a station subscribing to push: %d %s, want 401", rec.Code, rec.Body)
	}
	if subs := g.a.Subscriptions(); len(subs) != 0 {
		t.Errorf("subscriptions %+v, want none", subs)
	}
}

// The other side of a pairing stores its record through AddStation instead of the redeem route.
func TestAddStationRecordsAPairedStation(t *testing.T) {
	net := &tailnet{nodes: map[string]auth.TailnetNode{stationBIP: nodeB}}
	clk := &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	home := t.TempDir()
	g := openStationRig(t, home, clk, net)
	const minted = "fake-token-minted-for-b"
	err := g.a.AddStation(auth.NewStation{
		Station: station.Identity{ID: stationBID, Name: "Station B"}, Node: nodeB,
		Token: minted, PeerToken: fakeTokenStationB,
	})
	if err != nil {
		t.Fatalf("AddStation: %v", err)
	}
	restarted := openStationRig(t, home, clk, net)
	if got := restarted.asStation("GET", "/x", minted, alice, stationBIP); got.Code != 200 || got.Body.String() != "station="+stationBID+" device=" {
		t.Errorf("the added station's token: %d %q, want station %s", got.Code, got.Body, stationBID)
	}
	if rec := restarted.asStation("GET", "/x", fakeTokenStationB, alice, stationBIP); rec.Code != 401 {
		t.Errorf("the token the other station minted, presented here: %d, want 401", rec.Code)
	}
	if l, _ := restarted.stations(); len(l.Stations) != 1 || l.Stations[0].Name != "Station B" || l.Stations[0].Login != alice {
		t.Errorf("listed %+v, want station B", l.Stations)
	}
	if got := filesHolding(t, home, minted); len(got) != 0 {
		t.Errorf("the minted token is stored in the clear: %v", got)
	}
	if got := filesHolding(t, home, fakeTokenStationB); len(got) != 1 {
		t.Errorf("the other station's token is held in %v, want one file", got)
	}
}

// The merge token is the engineer's: a paired station's own token passes the middleware but must not get it.
func TestAStationTokenDoesNotGetTheMergeToken(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	srv := &server.Server{Known: auth.KnownBrowser, Bearer: auth.BearerDevice, StationOf: func(r *http.Request) string {
		id, _ := auth.StationID(r)
		return id
	}}
	g.h = g.a.Middleware(srv.Handler())
	if rec := g.asStation("GET", "/api/v1/merge-token", token, alice, stationBIP); rec.Code != http.StatusForbidden {
		t.Errorf("a station asking for the merge token: %d %s; want 403", rec.Code, rec.Body)
	}
}
