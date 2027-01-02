package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"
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

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
	"github.com/jbuffin/admiral/internal/testexe"
	"github.com/jbuffin/admiral/internal/testnet"
)

// Add station on the Mac that types the code: its checks, the redeem at the other station and the record it keeps.

const (
	aIP             = "100.64.0.11"
	aDNS            = "station-a.tailnet.ts.net"
	fakeTokenFromA  = "fake-token-minted-by-a"
	fakeStationCode = "ABCD-EFGH"
)

var nodeA = auth.TailnetNode{StableID: "nStationA", Name: aDNS, Login: alice}

type sent struct{ method, path, authorization, body string }

// otherStation answers as station A's version and pair routes.
type otherStation struct {
	mu            sync.Mutex
	seen          []sent
	versionStatus int
	version       string
	versions      []int
	capabilities  []string
	pairStatus    int
	pairBody      string
	redirect      map[string]string // path to the URL it redirects to
	holdPair      func()
	identity      map[string]string // the version answer's station; nil is Station A
}

func (o *otherStation) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	o.mu.Lock()
	o.seen = append(o.seen, sent{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(body)})
	to, hold := o.redirect[r.URL.Path], o.holdPair
	o.mu.Unlock()
	if to != "" {
		http.Redirect(w, r, to+r.URL.Path, http.StatusTemporaryRedirect)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/version":
		w.WriteHeader(o.versionStatus)
		identity := o.identity
		if identity == nil {
			identity = map[string]string{"id": stationAID, "name": "Station A"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"version": o.version, "api_versions": o.versions, "capabilities": o.capabilities,
			"station": identity})
	case "POST /api/v1/stations/pair":
		if hold != nil {
			hold()
		}
		w.WriteHeader(o.pairStatus)
		_, _ = w.Write([]byte(o.pairBody))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (o *otherStation) requests(path string) []sent {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []sent
	for _, s := range o.seen {
		if path == "" || s.path == path {
			out = append(out, s)
		}
	}
	return out
}

// adder is station B with station A on its tailnet.
type adder struct {
	*rig
	net      *tailnet
	other    *otherStation
	peers    []auth.TailnetPeer
	peersErr error
	apis     []int
	// When this computer's Tailscale key expires.
	ownExpiry    time.Time
	ownExpiryErr error
}

func newAdder(t *testing.T, change ...func(*adder)) *adder {
	t.Helper()
	b := &adder{
		net:   &tailnet{nodes: map[string]auth.TailnetNode{aIP: nodeA}},
		other: &otherStation{versionStatus: 200, version: "0.42.0", versions: []int{1}, capabilities: []string{"stations", "station-groups"}, pairStatus: 200, pairBody: `{"station":{"id":"` + stationAID + `","name":"Station A"},"token":"` + fakeTokenFromA + `"}`},
		peers: []auth.TailnetPeer{{DNSName: aDNS, HostName: "Studio", IPs: []string{aIP}, Online: true}},
		apis:  []int{1},
	}
	for _, c := range change {
		c(b)
	}
	b.rig = b.open(t, t.TempDir(), auth.WithWhois(b.net.whois))
	return b
}

func (b *adder) open(t *testing.T, home string, extra ...auth.Option) *rig {
	t.Helper()
	srv := httptest.NewServer(b.other)
	t.Cleanup(srv.Close)
	rc := &remoteCfg{}
	clk := &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	// Listing the stations asks a seeded record too: it may be asked its status and nothing else.
	stationC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" && r.URL.Path != "/api/v1/stations/summary" {
			t.Errorf("station C was asked %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(stationC.Close)
	opts := append([]auth.Option{
		auth.WithClock(clk.Now), auth.WithRemote(rc.get),
		auth.WithStation(station.Identity{ID: stationBID, Name: "Station B"}),
		auth.WithPeers(func(context.Context) ([]auth.TailnetPeer, error) { return b.peers, b.peersErr }),
		auth.WithAPIVersions(b.apis),
		auth.WithOwnKeyExpiry(func(context.Context) (time.Time, error) { return b.ownExpiry, b.ownExpiryErr }),
		auth.WithPeerURL(func(dns string) string {
			if dns == "station-c.tailnet.ts.net" {
				return stationC.URL
			}
			if dns != aDNS {
				t.Errorf("asked for the URL of %q, want %q", dns, aDNS)
			}
			return srv.URL
		}),
	}, extra...)
	a, err := auth.New(home, "7420", opts...)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		sid, _ := auth.StationID(r)
		_, _ = w.Write([]byte("station=" + sid))
	})
	g := &rig{t: t, home: home, clk: clk, a: a, h: a.Middleware(mux), remote: rc}
	g.allow(alice)
	return g
}

func addBody(name string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "code": fakeStationCode})
	return string(b)
}

func (b *adder) add(name string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.local("POST", "/api/stations", addBody(name))
}

// wantRefusedAdd checks a refusal that says every one of reasons, and left no record.
func (b *adder) wantRefusedAdd(rec *httptest.ResponseRecorder, reasons ...string) {
	b.t.Helper()
	if rec.Code < 400 || rec.Code > 499 {
		b.t.Errorf("status %d %s, want a 4xx", rec.Code, rec.Body)
	}
	got := errorText(b.t, rec)
	if got == "" {
		b.t.Errorf("no reason in %s", rec.Body)
	}
	for _, r := range reasons {
		if !strings.Contains(strings.ToLower(got), strings.ToLower(r)) {
			b.t.Errorf("reason %q does not say %q", got, r)
		}
	}
	if l, _ := b.stations(); len(l.Stations) != 0 {
		b.t.Errorf("a refused add left a record: %+v", l.Stations)
	}
}

func (b *adder) wantNeverRedeemed() {
	b.t.Helper()
	if got := b.other.requests("/api/v1/stations/pair"); len(got) != 0 {
		b.t.Errorf("the other station's pair route was called, which could spend its code: %+v", got)
	}
}

// wantAdded checks the success answer, which names the station paired with.
func (b *adder) wantAdded(rec *httptest.ResponseRecorder) {
	b.t.Helper()
	var out struct {
		Station struct{ ID, Name string }
	}
	if rec.Code/100 != 2 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Station.ID != stationAID || out.Station.Name != "Station A" {
		b.t.Fatalf("add: %d %s, want 2xx naming station A", rec.Code, rec.Body)
	}
}

func TestAddStationPairsAndRecordsBothTokens(t *testing.T) {
	b := newAdder(t)
	rec := b.add("station-a")
	b.wantAdded(rec)
	for _, s := range b.other.requests("") {
		if s.authorization != "" {
			t.Errorf("%s %s sent Authorization %q to a station with no token for us yet", s.method, s.path, s.authorization)
		}
	}
	pairs := b.other.requests("/api/v1/stations/pair")
	var body struct {
		Code, Token string
		Station     struct{ ID, Name string }
	}
	if len(pairs) != 1 || json.Unmarshal([]byte(pairs[0].body), &body) != nil {
		t.Fatalf("pair requests %+v, want one", pairs)
	}
	if body.Code != fakeStationCode || body.Station.ID != stationBID || body.Station.Name != "Station B" || body.Token == "" || body.Token == fakeTokenFromA {
		t.Errorf("pair body %s, want the code, station B's identity and a token minted for A", pairs[0].body)
	}
	l, raw := b.stations()
	if len(l.Stations) != 1 {
		t.Fatalf("stations %s, want station A", raw)
	}
	if s := l.Stations[0]; s.ID != stationAID || s.Name != "Station A" || s.Login != alice || s.Node != aDNS {
		t.Errorf("record %+v, want A with the login and node whois gave", s)
	}
	if strings.Contains(raw+rec.Body.String(), body.Token) || strings.Contains(raw+rec.Body.String(), fakeTokenFromA) {
		t.Errorf("a token left this station in %s %s", raw, rec.Body)
	}
	// The record must bind the token B minted to A's node, or A is refused on its first call.
	r := tailReq(alice)
	r.target, r.hdr["Authorization"], r.hdr["X-Forwarded-For"] = "/x", "Bearer "+body.Token, aIP
	if got := b.do(r); got.Code != 200 || got.Body.String() != "station="+stationAID {
		t.Errorf("A calling back with the token B minted: %d %q", got.Code, got.Body)
	}
	if got := filesHolding(t, b.home, fakeTokenFromA); len(got) != 1 {
		t.Errorf("A's token is held in %v, want one file", got)
	}
}

func TestAddStationResolvesTheNameThreeWays(t *testing.T) {
	for _, name := range []string{"station-a", aDNS, "Studio"} {
		t.Run(name, func(t *testing.T) {
			b := newAdder(t, func(b *adder) {
				b.peers = append(b.peers, auth.TailnetPeer{DNSName: "phone.tailnet.ts.net", HostName: "Phone", IPs: []string{"100.64.0.77"}, Online: true})
			})
			b.wantAdded(b.add(name))
		})
	}
}

// Host names are chosen by each machine, so one must not shadow another's full name.
func TestAddStationTakesAnExactFullNameOverAnotherMacsHostName(t *testing.T) {
	b := newAdder(t, func(b *adder) {
		b.peers = append(b.peers, auth.TailnetPeer{DNSName: "other.tailnet.ts.net", HostName: aDNS, IPs: []string{"100.64.0.12"}, Online: true})
	})
	b.wantAdded(b.add(strings.ToUpper(aDNS) + "."))
}

func (b *adder) seedStationA(nodeID string) {
	b.t.Helper()
	err := b.a.AddStation(auth.NewStation{
		Station: station.Identity{ID: stationAID, Name: "Station C"},
		Node:    auth.TailnetNode{StableID: nodeID, Name: "station-c.tailnet.ts.net", Login: alice},
		Token:   "fake-token-for-c", PeerToken: "fake-token-from-c",
	})
	if err != nil {
		b.t.Fatalf("AddStation: %v", err)
	}
}

func TestAddStationRefusesAnIDPairedFromAnotherNode(t *testing.T) {
	b := newAdder(t)
	b.seedStationA("nStationC")
	_, before := b.stations()
	rec := b.add("station-a")
	if rec.Code != http.StatusConflict {
		t.Errorf("status %d %s, want 409", rec.Code, rec.Body)
	}
	got := errorText(t, rec)
	for _, want := range []string{"station id", "Station C", "station-c.tailnet.ts.net", "admiral stations remove"} {
		if !strings.Contains(got, want) {
			t.Errorf("reason %q does not say %q", got, want)
		}
	}
	if _, after := b.stations(); after != before {
		t.Errorf("the record changed from %s to %s", before, after)
	}
	if len(filesHolding(t, b.home, fakeTokenFromA)) != 0 {
		t.Error("kept the token of the refused station")
	}
}

func TestAddStationReplacesTheRecordFromTheSameNode(t *testing.T) {
	b := newAdder(t)
	b.seedStationA(nodeA.StableID)
	b.wantAdded(b.add("station-a"))
	if l, raw := b.stations(); len(l.Stations) != 1 || l.Stations[0].Name != "Station A" {
		t.Errorf("stations %s, want the one record replaced", raw)
	}
}

func TestAddStationChecksBeforeItSpendsTheCode(t *testing.T) {
	whoisA := func(change func(*auth.TailnetNode)) func(*adder) {
		return func(b *adder) {
			n := nodeA
			change(&n)
			b.net.nodes[aIP] = n
		}
	}
	cases := []struct {
		name    string
		target  string
		change  func(*adder)
		reasons []string
	}{
		{"no such Mac", "nowhere", nil, []string{"no Mac named", "nowhere"}},
		{"a failing tailscale status", "station-a", func(b *adder) { b.peersErr = errors.New("tailscale status timed out") }, []string{"tailscale"}},
		{"two Macs of that name", "Studio", func(b *adder) {
			b.peers = append(b.peers, auth.TailnetPeer{DNSName: "studio-2.tailnet.ts.net", HostName: "Studio", IPs: []string{"100.64.0.12"}, Online: true})
		}, []string{"more than one"}},
		{"a tagged Mac", "station-a", whoisA(func(n *auth.TailnetNode) { n.Tags = []string{"tag:server"} }), []string{"tag"}},
		{"a login not allowed here", "station-a", whoisA(func(n *auth.TailnetNode) { n.Login = "carol@example.com" }), []string{"login"}},
		{"a node with no id", "station-a", whoisA(func(n *auth.TailnetNode) { n.StableID = "" }), []string{"no node"}},
		{"a failing whois", "station-a", func(b *adder) { b.net.err = errors.New("whois timed out") }, []string{"could not ask tailscale"}},
		{"not Admiral", "station-a", func(b *adder) { b.other.versionStatus = http.StatusNotFound }, []string{"not reachable as Admiral", "404"}},
		{"a refusing Admiral", "station-a", func(b *adder) { b.other.versionStatus = http.StatusUnauthorized }, []string{"not reachable as Admiral", "401"}},
		{"no shared API version", "station-a", func(b *adder) { b.other.versions = []int{2} }, []string{"update"}},
		{"no stations capability", "station-a", func(b *adder) { b.other.capabilities = []string{"ships"} }, []string{"update"}},
		{"no group-join capability", "station-a", func(b *adder) { b.other.capabilities = []string{"stations"} }, []string{"update"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var change []func(*adder)
			if c.change != nil {
				change = append(change, c.change)
			}
			b := newAdder(t, change...)
			b.wantRefusedAdd(b.add(c.target), c.reasons...)
			b.wantNeverRedeemed()
		})
	}
}

// seedMember records a station of another ID than the one being added.
func (b *adder) seedMember(name, nodeID string) string {
	b.t.Helper()
	id := strings.Repeat("d", 32)
	err := b.a.AddStation(auth.NewStation{
		Station: station.Identity{ID: id, Name: name},
		Node:    auth.TailnetNode{StableID: nodeID, Name: "station-c.tailnet.ts.net", Login: alice},
		Token:   "fake-token-for-d", PeerToken: "fake-token-from-d",
	})
	if err != nil {
		b.t.Fatalf("AddStation: %v", err)
	}
	return id
}

func TestAddStationRefusesATakenNameBeforeItSpendsTheCode(t *testing.T) {
	const taken = "another station is already named %s; rename one of them first"
	cases := []struct {
		name         string
		theirs       string
		member, node string // a station already in the group
		want         string
	}{
		{"this station's name", "Station B", "", "", fmt.Sprintf(taken, "Station B")},
		{"in other case", "STATION b", "", "", fmt.Sprintf(taken, "STATION b")},
		{"behind invisible characters", "\u202eStation B\u200b", "", "", fmt.Sprintf(taken, "Station B")},
		{"a member's name", "station c", "Station C", "nStationC", fmt.Sprintf(taken, "station c")},
		{"the name of the same computer's old station", "Studio", "Studio", nodeA.StableID,
			"another station is already named Studio, paired from this same computer; if it was reinstalled, remove the old station first"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newAdder(t, func(b *adder) { b.other.identity = map[string]string{"id": stationAID, "name": c.theirs} })
			old := ""
			if c.member != "" {
				old = b.seedMember(c.member, c.node)
			}
			before, _ := b.stations()
			rec := b.add("station-a")
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status %d %s, want 400", rec.Code, rec.Body)
			} else if got := errorText(t, rec); got != c.want {
				t.Errorf("reason %q, want %q", got, c.want)
			}
			b.wantNeverRedeemed()
			if after, raw := b.stations(); len(after.Stations) != len(before.Stations) {
				t.Errorf("a refused add changed the stations: %s", raw)
			}
			if c.node != nodeA.StableID {
				return
			}
			if rec := b.local("DELETE", "/api/stations/"+old, ""); rec.Code != http.StatusNoContent {
				t.Fatalf("remove the old station: %d %s", rec.Code, rec.Body)
			}
			b.wantAdded(b.add("station-a"))
		})
	}
}

// An answer that names no usable station says nothing about its name.
func TestAddStationLetsThroughAStationThatNamesItselfUnusably(t *testing.T) {
	for name, identity := range map[string]map[string]string{
		"no id":                     {"name": "Station B"},
		"only invisible characters": {"id": stationAID, "name": "\u200b"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newAdder(t, func(b *adder) { b.other.identity = identity })
			b.wantAdded(b.add("station-a"))
		})
	}
}

// A record a removal could not clear is gone by the time the pairing saves, so its name takes nothing.
func TestAddStationIgnoresTheNameOfARecordARemovalLeft(t *testing.T) {
	b := newAdder(t, func(b *adder) { b.other.identity = map[string]string{"id": stationAID, "name": "Studio"} })
	b.seedMember("Studio", "nStationC")
	mark := []byte(`{"by":"Station C","at":"2026-01-01T11:00:00Z"}`)
	if err := os.WriteFile(filepath.Join(b.home, "station-removed.json"), mark, 0o600); err != nil {
		t.Fatal(err)
	}
	b.rig = b.open(t, b.home, auth.WithWhois(b.net.whois))
	b.wantAdded(b.add("station-a"))
}

func TestAddStationInLANModeSaysStationsPairOnlyOverTailscale(t *testing.T) {
	b := newAdder(t)
	b.setMode(false)
	b.wantRefusedAdd(b.add("station-a"), "stations pair only over Tailscale")
	if got := b.other.requests(""); len(got) != 0 {
		t.Errorf("called the other station: %+v", got)
	}
}

func TestAddStationWithoutWhoisAddsNothing(t *testing.T) {
	b := newAdder(t)
	b.rig = b.open(t, t.TempDir())
	b.wantRefusedAdd(b.add("station-a"))
	b.wantNeverRedeemed()
}

// A dev build and a release pair: only the API versions are compared.
func TestAddStationIgnoresTheBuildVersion(t *testing.T) {
	b := newAdder(t, func(b *adder) { b.other.version, b.other.versions, b.apis = "dev", []int{2, 3}, []int{1, 2} })
	b.wantAdded(b.add("station-a"))
}

func TestAddStationAndDiscoveredAllowAPairedDevice(t *testing.T) {
	for name, device := range map[string]func(*adder) req{
		"a paired LAN device": func(b *adder) req { return lanReq(bearer(b.pairLAN())) },
		"a paired tailnet device": func(b *adder) req {
			token := b.pairTail(alice)
			r := tailReq(alice)
			r.hdr["Authorization"] = "Bearer " + token
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newAdder(t)
			r := device(b)
			r.method, r.target = "GET", "/api/stations/discovered"
			var out struct {
				Discovered []struct {
					DNSName string `json:"dnsName"`
				} `json:"discovered"`
			}
			if rec := b.do(r); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Discovered) != 1 || out.Discovered[0].DNSName != aDNS {
				t.Errorf("discovered: %d %s, want 200 listing %s", rec.Code, rec.Body, aDNS)
			}
			r.method, r.target, r.body = "POST", "/api/stations", addBody("station-a")
			r.hdr["Content-Type"] = "application/json"
			b.wantAdded(b.do(r))
		})
	}
}

func TestAddStationAndDiscoveredRefuseAStation(t *testing.T) {
	b := newAdder(t)
	b.seedStationA("n-elsewhere")
	const stationIP = "100.64.9.9"
	b.net.set(stationIP, auth.TailnetNode{StableID: "n-elsewhere", Name: "station-c.tailnet.ts.net", Login: alice})
	station := func() req {
		r := tailReq(alice)
		r.hdr["Authorization"], r.hdr["X-Forwarded-For"] = "Bearer fake-token-for-c", stationIP
		r.hdr["Content-Type"] = "application/json"
		return r
	}
	// The token must really be a station's, or a refusal below proves nothing about stations.
	probe := station()
	probe.method, probe.target = "GET", "/x"
	if rec := b.do(probe); rec.Code != 200 || rec.Body.String() != "station="+stationAID {
		t.Fatalf("the station token does not authenticate: %d %q", rec.Code, rec.Body)
	}
	for _, route := range []struct{ method, target, body string }{
		{"GET", "/api/stations/discovered", ""},
		{"POST", "/api/stations", addBody("station-a")},
	} {
		r := station()
		r.method, r.target, r.body = route.method, route.target, route.body
		if rec := b.do(r); rec.Code != http.StatusForbidden || errorText(t, rec) == "" {
			t.Errorf("%s %s: %d %s, want 403 with a reason", r.method, r.target, rec.Code, rec.Body)
		}
	}
	if got := b.other.requests(""); len(got) != 0 {
		t.Errorf("a station made this station call out: %+v", got)
	}
}

func TestAddStationSaysTheOtherStationRefused(t *testing.T) {
	for status, reason := range map[int]string{
		http.StatusBadRequest:      "that code is wrong, used or expired",
		http.StatusTooManyRequests: "too many wrong codes; wait a few minutes",
		http.StatusForbidden:       "this Tailscale login is not allowed",
	} {
		t.Run(reason, func(t *testing.T) {
			b := newAdder(t, func(b *adder) {
				b.other.pairStatus, b.other.pairBody = status, `{"error":"`+reason+`"}`
			})
			rec := b.add("station-a")
			b.wantRefusedAdd(rec, aDNS+" refused: "+reason)
			if rec.Code != status {
				t.Errorf("status %d, want the other station's %d", rec.Code, status)
			}
		})
	}
}

func TestAddStationFollowsNoRedirectToAnotherHost(t *testing.T) {
	for _, path := range []string{"/api/v1/version", "/api/v1/stations/pair"} {
		t.Run(path, func(t *testing.T) {
			elsewhere := &otherStation{versionStatus: 200, versions: []int{1}, capabilities: []string{"stations", "station-groups"}, pairStatus: 200, pairBody: `{}`}
			srv := httptest.NewServer(elsewhere)
			t.Cleanup(srv.Close)
			to := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
			b := newAdder(t, func(b *adder) { b.other.redirect = map[string]string{path: to} })
			rec := b.add("station-a")
			if rec.Code < 400 || errorText(t, rec) == "" {
				t.Errorf("status %d %s, want a refusal with a reason", rec.Code, rec.Body)
			}
			if got := elsewhere.requests(""); len(got) != 0 {
				t.Errorf("followed the redirect: %+v", got)
			}
		})
	}
}

func TestStationGroupAnAddOnlyTheOtherSideSavedSaysWhatToDo(t *testing.T) {
	testexe.NeedFileModes(t)
	b := newAdder(t)
	if err := testexe.ChmodDir(b.home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(b.home, 0o700) })
	if _, err := os.Create(filepath.Join(b.home, "probe")); err == nil {
		t.Skip("the directory is writable despite 0500 (running as root?)")
	}
	rec := b.add("station-a")
	if rec.Code < 400 {
		t.Fatalf("add with an unwritable store: %d %s, want an error", rec.Code, rec.Body)
	}
	got := errorText(t, rec)
	for _, want := range []string{"Station A", "nothing", "add it again", "admiral stations leave"} {
		if !strings.Contains(got, want) {
			t.Errorf("error %q does not say %q", got, want)
		}
	}
	if n := len(b.other.requests("/api/v1/stations/pair")); n != 1 {
		t.Errorf("redeemed %d times, want once with no retry", n)
	}
}

// The other station has spent the code by now, so a caller that gives up must not leave only that side paired.
func TestAddStationSavesAfterItsCallerGivesUp(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	b := newAdder(t, func(b *adder) {
		b.other.holdPair = func() { close(arrived); <-release }
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "POST", "/api/stations", strings.NewReader(addBody("station-a")))
	r.RemoteAddr, r.Host = loopback, "127.0.0.1:7420"
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); b.h.ServeHTTP(rec, known(r)) }()
	select {
	case <-arrived:
	case <-done:
		t.Fatalf("answered without redeeming: %d %s", rec.Code, rec.Body)
	}
	cancel()
	close(release)
	<-done
	if l, raw := b.stations(); len(l.Stations) != 1 {
		t.Errorf("stations %s, want station A saved", raw)
	}
}

func TestAddStationRefusalCallsALinuxMachineAComputer(t *testing.T) {
	defer computer.SetGOOS("linux")()
	b := newAdder(t)
	b.wantRefusedAdd(b.add("nowhere"), "no computer named", "nowhere")
}

// localNoon is a date that reads the same in every time zone.
func localNoon(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 12, 0, 0, 0, time.Local)
}

func keyWarning(computerName, date string) string {
	return "The Tailscale key of " + computerName + " expires on " + date +
		". If it stays on all the time, turn key expiry off for it in the Tailscale admin console, or it goes offline that day."
}

func TestAddStationWarnsWhenAKeyWillExpire(t *testing.T) {
	// The rig's clock reads January 1, 2026.
	theirs, own, past := localNoon(2026, time.March, 3), localNoon(2026, time.April, 4), localNoon(2025, time.December, 1)
	theirLine, ownLine := keyWarning(aDNS, "March 3, 2026"), keyWarning(computer.Here(), "April 4, 2026")
	cases := []struct {
		name         string
		theirs, own  time.Time
		ownExpiryErr error
		want         []string
	}{
		{"the added computer's", theirs, time.Time{}, nil, []string{theirLine}},
		{"this computer's", time.Time{}, own, nil, []string{ownLine}},
		{"both, the added one first", theirs, own, nil, []string{theirLine, ownLine}},
		{"neither, with key expiry off", time.Time{}, time.Time{}, nil, []string{}},
		{"dates already past", past, past, nil, []string{}},
		{"this computer's can't be read", theirs, time.Time{}, errors.New("tailscale status timed out"), []string{theirLine}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newAdder(t, func(b *adder) {
				b.peers[0].KeyExpiry = c.theirs
				b.ownExpiry, b.ownExpiryErr = c.own, c.ownExpiryErr
			})
			rec := b.add("station-a")
			b.wantAdded(rec)
			var out struct{ Warnings []string }
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Warnings == nil || !slices.Equal(out.Warnings, c.want) {
				t.Errorf("answer %s, want warnings %q", rec.Body, c.want)
			}
		})
	}
}

// Only a typed name shows these, since the picker leaves out a computer that does not answer as Admiral.
func TestAddStationSaysToCheckTailscaleModeWhenAComputerDoesNotAnswerAsAdmiral(t *testing.T) {
	const advice = "; check that Admiral is running there with Tailscale mode on"
	answers := func(status int, body string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
	}
	cases := []struct {
		name   string
		serves http.Handler // nil drops the connection
		reason string
	}{
		{"no answer", nil, ""},
		{"another status", answers(http.StatusNotFound, "no such page"), "it answered 404 Not Found"},
		{"not JSON", answers(http.StatusOK, "<html>a NAS</html>"), "its version answer is not JSON"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDiscovery(t)
			dns := d.machine("nas")
			if c.serves == nil {
				d.urls[dns] = testnet.DroppedURL(t)
			} else {
				d.serves(dns, c.serves)
			}
			rec := d.add(dns)
			d.wantRefusedAdd(rec)
			got, start := errorText(t, rec), dns+" is not reachable as Admiral: "+c.reason
			if !strings.HasPrefix(got, start) || !strings.HasSuffix(got, advice) || c.reason != "" && got != start+advice {
				t.Errorf("reason %q, want %q then %q", got, start, advice)
			}
		})
	}
}
