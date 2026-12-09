// What each station is doing, as listing the stations reports it, and the summary route behind it.
package auth_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
)

const (
	fakeTokenMintedForB = "fake-token-minted-for-b"
	fleetCap            = 100
	nameCap             = 64
)

type fleetView struct{ Key, Name string }

type statusView struct {
	ID, Name string
	Online   bool
	Version  string
	Ships    int
	Fleets   []fleetView
	Missing  []string
	LastSeen time.Time
	Reason   string
}

type statusList struct {
	Self     statusView
	Stations []statusView
}

// fakePeer answers another station's version and summary routes.
type fakePeer struct {
	mu      sync.Mutex
	seen    []sent
	version map[string]any
	summary map[string]any
	// load is the load route's body as sent, so a test can send what is not JSON.
	load       string
	loadStatus int
	// hold, when set, runs before any answer.
	hold func(*http.Request)
}

func newFakePeer() *fakePeer {
	return &fakePeer{
		version: map[string]any{"version": "0.42.0", "api_versions": []int{1}, "capabilities": []string{"stations", "station-groups", "station-status", "station-load", "fleet-relay"}},
		summary: map[string]any{"version": "0.42.0", "ships": 3, "fleets": []map[string]string{{"key": "work", "name": "Work Fleet"}}},
	}
}

func (f *fakePeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, sent{method: r.Method, path: r.URL.Path, authorization: r.Header.Get("Authorization")})
	version, summary, hold := f.version, f.summary, f.hold
	load, loadStatus := f.load, f.loadStatus
	f.mu.Unlock()
	if hold != nil {
		hold(r)
	}
	if r.URL.Path == "/api/v1/station/load" && loadStatus != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(loadStatus)
		_, _ = w.Write([]byte(load))
		return
	}
	var answer map[string]any
	switch r.URL.Path {
	case "/api/version":
		answer = version
	case "/api/stations/summary", "/api/v1/stations/summary":
		answer = summary
	}
	if answer == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func (f *fakePeer) change(change func(*fakePeer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakePeer) requests() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

// statusRig is station A paired with station B, which a fake answers for.
type statusRig struct {
	*rig
	peer *fakePeer
	srv  *httptest.Server
	net  *tailnet
}

var thisMac = auth.Summary{Version: "0.43.0", Ships: 2, Fleets: []auth.FleetSummary{{Key: "home", Name: "Home Fleet"}}}

func openStatus(t *testing.T, home string, clk *clock, net *tailnet, urls func(dns string) string, extra ...auth.Option) *rig {
	t.Helper()
	rc := &remoteCfg{}
	opts := append([]auth.Option{
		auth.WithClock(clk.Now), auth.WithRemote(rc.get), auth.WithWhois(net.whois),
		auth.WithStation(station.Identity{ID: stationAID, Name: "Station A"}),
		auth.WithBaseURL(func() string { return "http://192.168.1.10:7420" }),
		auth.WithAPIVersions([]int{1}), auth.WithPeerURL(urls),
		auth.WithSummary(func() auth.Summary { return thisMac }),
	}, extra...)
	a, err := auth.New(home, "7420", opts...)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("next")) })
	g := &rig{t: t, home: home, clk: clk, a: a, h: a.Middleware(mux), remote: rc}
	g.allow(alice)
	return g
}

func newStatusRig(t *testing.T, extra ...auth.Option) *statusRig {
	t.Helper()
	p := &statusRig{peer: newFakePeer(), net: &tailnet{nodes: map[string]auth.TailnetNode{stationBIP: nodeB}}}
	p.srv = httptest.NewServer(p.peer)
	t.Cleanup(p.srv.Close)
	home := t.TempDir()
	writeIdentity(t, home, `{"id":"`+stationAID+`","name":"Station A"}`)
	clk := &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	p.rig = openStatus(t, home, clk, p.net, func(string) string { return p.srv.URL }, extra...)
	p.pairB()
	return p
}

func (p *statusRig) pairB() {
	p.t.Helper()
	err := p.a.AddStation(auth.NewStation{Station: station.Identity{ID: stationBID, Name: "Station B"}, Node: nodeB,
		Token: fakeTokenMintedForB, PeerToken: fakeTokenStationB})
	if err != nil {
		p.t.Fatalf("AddStation: %v", err)
	}
}

// restartUnreachable restarts station A on the same home with nothing answering for B.
func (p *statusRig) restartUnreachable() {
	p.t.Helper()
	p.srv.Close()
	p.rig = openStatus(p.t, p.home, p.clk, p.net, func(string) string { return p.srv.URL })
}

func listStatus(g *rig) statusList {
	g.t.Helper()
	rec := g.local("GET", "/api/stations", "")
	var l statusList
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &l) != nil {
		g.t.Fatalf("GET /api/stations: %d %s", rec.Code, rec.Body)
	}
	return l
}

func (p *statusRig) list() statusList { return listStatus(p.rig) }

// b is the only paired station, as listed.
func (p *statusRig) b() statusView {
	p.t.Helper()
	l := p.list()
	if len(l.Stations) != 1 {
		p.t.Fatalf("stations %+v, want only B", l.Stations)
	}
	return l.Stations[0]
}

func wantStatus(t *testing.T, got statusView, online bool, version string, ships int, fleets []fleetView, missing []string) {
	t.Helper()
	if got.Online != online || got.Version != version || got.Ships != ships || !slices.Equal(got.Fleets, fleets) || !slices.Equal(got.Missing, missing) {
		t.Errorf("%s: online %t version %q ships %d fleets %v missing %v; want %t %q %d %v %v",
			got.Name, got.Online, got.Version, got.Ships, got.Fleets, got.Missing, online, version, ships, fleets, missing)
	}
}

var workFleet = []fleetView{{"work", "Work Fleet"}}

func TestStationListShowsEachStationsStatus(t *testing.T) {
	p := newStatusRig(t)
	p.clk.advance(2 * time.Minute)
	l := p.list()
	wantStatus(t, l.Self, true, "0.43.0", 2, []fleetView{{"home", "Home Fleet"}}, nil)
	if len(l.Stations) != 1 {
		t.Fatalf("stations %+v, want only B", l.Stations)
	}
	wantStatus(t, l.Stations[0], true, "0.42.0", 3, workFleet, nil)
	// Within the hour a token's use is not saved, so only the answer can have moved this.
	if seen := l.Stations[0].LastSeen; p.clk.Now().Sub(seen) > time.Minute {
		t.Errorf("last seen %s after an answer at %s", seen, p.clk.Now())
	}
	got := p.peer.requests()
	if len(got) != 2 || got[0].path != "/api/version" || !strings.HasSuffix(got[1].path, "/stations/summary") {
		t.Fatalf("asked B %+v, want its version and then its summary", got)
	}
	for _, r := range got {
		if r.method != "GET" || r.authorization != "Bearer "+fakeTokenStationB {
			t.Errorf("%s %s sent %q, want the token B minted", r.method, r.path, r.authorization)
		}
	}
}

func TestUnreachableStationIsOfflineWithWhatItLastSaid(t *testing.T) {
	p := newStatusRig(t)
	wantStatus(t, p.b(), true, "0.42.0", 3, workFleet, nil)
	answered := p.clk.Now()
	p.clk.advance(5 * time.Minute)
	p.srv.Close()
	got := p.b()
	wantStatus(t, got, false, "0.42.0", 3, workFleet, nil)
	if !got.LastSeen.Equal(answered) {
		t.Errorf("last seen %s, want the last answer at %s", got.LastSeen, answered)
	}
	p.restartUnreachable()
	wantStatus(t, p.b(), false, "0.42.0", 3, workFleet, nil)

	// Removing the station forgets it with its record.
	if rec := p.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	p.pairB()
	wantStatus(t, p.b(), false, "", 0, nil, nil)
}

func TestStationOnAnotherAPIVersionIsOffline(t *testing.T) {
	for name, c := range map[string]struct {
		versions []int
		reason   string
	}{
		"the other is older": {[]int{0}, "on a different API version · update Station B"},
		"this one is older":  {[]int{2}, "on a different API version · update Station A"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newStatusRig(t)
			wantStatus(t, p.b(), true, "0.42.0", 3, workFleet, nil)
			asked := len(p.peer.requests())
			p.peer.change(func(f *fakePeer) {
				f.version = map[string]any{"version": "0.50.0", "api_versions": c.versions, "capabilities": []string{"station-status"}}
			})
			got := p.b()
			wantStatus(t, got, false, "0.42.0", 3, workFleet, nil)
			if got.Reason != c.reason {
				t.Errorf("reason %q, want %q", got.Reason, c.reason)
			}
			if got := p.peer.requests()[asked:]; len(got) != 1 || got[0].path != "/api/version" {
				t.Errorf("asked it %+v, want only its version", got)
			}
		})
	}
}

// advertised is what this station's build advertises: the three probed names and one more.
var advertised = []string{"stations", "station-groups", "station-status", "station-load", "fleet-relay", "bridge"}

func TestStationWithoutTheStatusCapabilityIsOnlineAndNamesIt(t *testing.T) {
	old := map[string]any{"version": "0.9.0", "api_versions": []int{1}, "capabilities": []string{"stations", "station-groups"}}
	t.Run("never seen with it", func(t *testing.T) {
		p := newStatusRig(t, auth.WithCapabilities(advertised))
		p.peer.change(func(f *fakePeer) { f.version, f.summary = old, nil })
		wantStatus(t, p.b(), true, "0.9.0", 0, nil, []string{"station-status", "station-load", "fleet-relay", "bridge"})
		if got := p.peer.requests(); len(got) != 1 {
			t.Errorf("asked it %+v, want only its version", got)
		}
	})
	t.Run("after it had it", func(t *testing.T) {
		p := newStatusRig(t, auth.WithCapabilities(advertised))
		p.peer.change(func(f *fakePeer) {
			f.version = map[string]any{"version": "0.42.0", "api_versions": []int{1}, "capabilities": advertised}
		})
		wantStatus(t, p.b(), true, "0.42.0", 3, workFleet, nil)
		p.peer.change(func(f *fakePeer) { f.version, f.summary = old, nil })
		wantStatus(t, p.b(), true, "0.9.0", 3, workFleet, []string{"station-status", "station-load", "fleet-relay", "bridge"})
	})
}

func TestStationWhoseSummaryFailsIsOnlineWithWhatItLastSaid(t *testing.T) {
	p := newStatusRig(t)
	wantStatus(t, p.b(), true, "0.42.0", 3, workFleet, nil)
	p.peer.change(func(f *fakePeer) {
		f.version = map[string]any{"version": "0.44.0", "api_versions": []int{1}, "capabilities": []string{"station-status", "station-load", "fleet-relay"}}
		f.summary = nil
	})
	wantStatus(t, p.b(), true, "0.44.0", 3, workFleet, nil)
	p.restartUnreachable()
	wantStatus(t, p.b(), false, "0.44.0", 3, workFleet, nil)
}

func TestStationListShowsTheAnswerItCouldNotSave(t *testing.T) {
	p := newStatusRig(t)
	// A folder in the store's place fails every later save.
	store := filepath.Join(p.home, "stations.json")
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(store, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, p.b(), true, "0.42.0", 3, workFleet, nil)
}

func TestStationListCapsWhatAStationSays(t *testing.T) {
	p := newStatusRig(t)
	long := "  " + strings.Repeat("é", 100) + "  "
	var fleets []map[string]string
	for i := range fleetCap + 50 {
		fleets = append(fleets, map[string]string{"key": fmt.Sprintf("%d%s", i, long), "name": long})
	}
	p.peer.change(func(f *fakePeer) {
		f.version = map[string]any{"version": long, "api_versions": []int{1}, "capabilities": []string{"station-status"}}
		f.summary = map[string]any{"version": "0.42.0", "ships": -5, "fleets": fleets}
	})
	got := p.b()
	if got.Ships != 0 {
		t.Errorf("ships %d, want 0 for a negative count", got.Ships)
	}
	if n := utf8.RuneCountInString(got.Version); n != nameCap {
		t.Errorf("version has %d runes, want %d", n, nameCap)
	}
	if !got.Online || len(got.Fleets) != fleetCap {
		t.Fatalf("online %t with %d fleets, want online with %d", got.Online, len(got.Fleets), fleetCap)
	}
	if name := got.Fleets[0].Name; name != strings.Repeat("é", nameCap) {
		t.Errorf("fleet name has %d runes, want the trimmed first %d", utf8.RuneCountInString(name), nameCap)
	}
	if n := utf8.RuneCountInString(got.Fleets[0].Key); n != nameCap {
		t.Errorf("fleet key has %d runes, want %d", n, nameCap)
	}
}

func TestStationListGivesUpOnASilentStation(t *testing.T) {
	p := newStatusRig(t, auth.WithStatusDeadline(200*time.Millisecond))
	// Only the caller giving up ends the hold; go test -timeout guards a listing that never does.
	p.peer.change(func(f *fakePeer) {
		f.hold = func(r *http.Request) { <-r.Context().Done() }
	})
	start := time.Now()
	l := p.list()
	// 2.5 s is the default deadline, which the injected one replaces.
	if took := time.Since(start); took >= 2500*time.Millisecond {
		t.Errorf("listing took %s, want the injected deadline to end it", took)
	}
	if len(l.Stations) != 1 || l.Stations[0].Online {
		t.Errorf("stations %+v, want B offline", l.Stations)
	}
	if len(p.peer.requests()) == 0 {
		t.Error("B was never asked")
	}
}

// Each station answers only once both have been asked, so asking one after the other loses the first.
func TestStationsAreAskedAtOnce(t *testing.T) {
	const stationCID = "cccccccccccccccccccccccccccccccc"
	var both sync.WaitGroup
	both.Add(2)
	met := make(chan struct{})
	go func() { both.Wait(); close(met) }()
	hold := func() func(*http.Request) {
		var once sync.Once
		return func(r *http.Request) {
			once.Do(both.Done)
			select {
			case <-met:
			case <-r.Context().Done():
			}
		}
	}
	peers := map[string]*httptest.Server{}
	nodeC := auth.TailnetNode{StableID: "nStationC", Name: "station-c.tailnet.ts.net", Login: alice}
	for _, node := range []auth.TailnetNode{nodeB, nodeC} {
		f := newFakePeer()
		f.hold = hold()
		peers[node.Name] = httptest.NewServer(f)
		t.Cleanup(peers[node.Name].Close)
	}
	g := openStatus(t, t.TempDir(), &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}, &tailnet{},
		func(dns string) string { return peers[dns].URL })
	for id, node := range map[string]auth.TailnetNode{stationBID: nodeB, stationCID: nodeC} {
		err := g.a.AddStation(auth.NewStation{Station: station.Identity{ID: id, Name: node.Name}, Node: node,
			Token: "fake-token-for-" + node.StableID, PeerToken: "fake-token-from-" + node.StableID})
		if err != nil {
			t.Fatalf("AddStation: %v", err)
		}
	}
	l := listStatus(g)
	if len(l.Stations) != 2 || !l.Stations[0].Online || !l.Stations[1].Online {
		t.Errorf("stations %+v, want both online", l.Stations)
	}
}

func TestSummaryIsOnlyForAPairedStation(t *testing.T) {
	p := newStatusRig(t)
	device := p.pairLAN()
	refused := map[string]req{
		"this Mac":        {remote: loopback, host: "127.0.0.1:7420"},
		"a device":        lanReq(bearer(device)),
		"a signed-in tab": lanReq(map[string]string{"Cookie": cookieKey + "=" + device}),
	}
	for name, r := range refused {
		r.target = "/api/stations/summary"
		if rec := p.do(r); rec.Code != http.StatusForbidden || errorText(t, rec) == "" {
			t.Errorf("%s: %d %s, want 403 with a reason", name, rec.Code, rec.Body)
		}
	}
	rec := p.asStation("GET", "/api/stations/summary", fakeTokenMintedForB, alice, stationBIP)
	var got struct {
		Version string
		Ships   int
		Fleets  []fleetView
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		got.Version != "0.43.0" || got.Ships != 2 || !slices.Equal(got.Fleets, []fleetView{{"home", "Home Fleet"}}) {
		t.Errorf("a station: %d %s, want this Mac's version, ship count and fleets", rec.Code, rec.Body)
	}
}
