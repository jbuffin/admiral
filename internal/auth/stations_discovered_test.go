package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/testnet"
)

// The tailnet Macs Add a station can offer, and the Online check it shares with the add itself.

// discovery is station B with any number of machines on its tailnet, each behind its own server.
type discovery struct {
	*adder
	urls  map[string]string // by DNS name; filled before the first request
	reads atomic.Int32
}

func newDiscovery(t *testing.T, extra ...auth.Option) *discovery {
	t.Helper()
	d := &discovery{adder: &adder{net: &tailnet{nodes: map[string]auth.TailnetNode{}}, other: &otherStation{}, apis: []int{1}}, urls: map[string]string{}}
	opts := append([]auth.Option{
		auth.WithWhois(d.net.whois),
		auth.WithPeers(func(context.Context) ([]auth.TailnetPeer, error) {
			d.reads.Add(1)
			return d.peers, d.peersErr
		}),
		auth.WithPeerURL(func(dns string) string {
			u, ok := d.urls[dns]
			if !ok {
				t.Errorf("asked for the URL of %q, which should not be called", dns)
			}
			return u
		}),
	}, extra...)
	d.rig = d.open(t, t.TempDir(), opts...)
	return d
}

func admiral() *otherStation {
	return &otherStation{versionStatus: 200, version: "0.42.0", versions: []int{1}, capabilities: []string{"stations", "station-groups"}}
}

// machine puts an online machine on the tailnet whose whois answers an allowed, untagged node.
func (d *discovery) machine(short string) (dns string) {
	n := len(d.peers)
	dns = short + ".tailnet.ts.net"
	ip := fmt.Sprintf("100.64.%d.%d", 1+n/200, 1+n%200)
	d.peers = append(d.peers, auth.TailnetPeer{DNSName: dns, HostName: short, IPs: []string{ip}, Online: true})
	d.net.set(ip, auth.TailnetNode{StableID: "n-" + short, Name: dns, Login: alice})
	return dns
}

func (d *discovery) serves(dns string, h http.Handler) {
	d.t.Helper()
	srv := httptest.NewServer(h)
	d.t.Cleanup(srv.Close)
	d.urls[dns] = srv.URL
}

func (d *discovery) mac(short string) (string, *otherStation) {
	d.t.Helper()
	dns, o := d.machine(short), admiral()
	d.serves(dns, o)
	return dns, o
}

func (d *discovery) peer(dns string) *auth.TailnetPeer {
	for i := range d.peers {
		if d.peers[i].DNSName == dns {
			return &d.peers[i]
		}
	}
	d.t.Fatalf("no peer %s", dns)
	return nil
}

func (d *discovery) node(dns string, change func(*auth.TailnetNode)) {
	ip := d.peer(dns).IPs[0]
	n := d.net.nodes[ip]
	change(&n)
	d.net.set(ip, n)
}

type discovered struct {
	DNSName   string `json:"dnsName"`
	ShortName string `json:"shortName"`
	HostName  string `json:"hostName"`
	OK        bool   `json:"ok"`
	Reason    string `json:"reason"`
	Warning   string `json:"warning"`
}

func (d *discovery) get() *httptest.ResponseRecorder {
	d.t.Helper()
	return d.local("GET", "/api/stations/discovered", "")
}

func (d *discovery) list() map[string]discovered {
	d.t.Helper()
	rec := d.get()
	var out struct {
		Discovered []discovered `json:"discovered"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Discovered == nil {
		d.t.Fatalf(`GET /api/stations/discovered: %d %s, want 200 {"discovered": […]}`, rec.Code, rec.Body)
	}
	got := map[string]discovered{}
	for _, e := range out.Discovered {
		if _, twice := got[e.DNSName]; twice {
			d.t.Errorf("%s is listed twice", e.DNSName)
		}
		got[e.DNSName] = e
	}
	return got
}

func wantOnly(t *testing.T, got map[string]discovered, want ...string) {
	t.Helper()
	ok := len(got) == len(want)
	for _, dns := range want {
		if _, found := got[dns]; !found {
			ok = false
		}
	}
	if !ok {
		t.Errorf("listed %+v, want exactly %v", got, want)
	}
}

func TestDiscoveredListsAMacThatPassesEveryCheck(t *testing.T) {
	d := newDiscovery(t)
	// Longer than a cleaned name may be: the picker sends the DNS name back, so it is never cut.
	short := "studio-" + strings.Repeat("x", 56)
	dns, _ := d.mac(short)
	d.peer(dns).HostName = "  " + strings.Repeat("é", 70) + "  "
	got := d.list()
	wantOnly(t, got, dns)
	want := discovered{DNSName: dns, ShortName: short, HostName: strings.Repeat("é", 64), OK: true}
	if got[dns] != want {
		t.Errorf("entry %+v, want %+v", got[dns], want)
	}
}

func TestDiscoveredGreysOutAMacWithTheCheckItFailed(t *testing.T) {
	cases := []struct {
		name    string
		change  func(d *discovery, dns string, o *otherStation)
		reasons []string
		called  bool
		unnamed bool // the reason names no DNS name
	}{
		{"tagged", func(d *discovery, dns string, _ *otherStation) {
			d.node(dns, func(n *auth.TailnetNode) { n.Tags = []string{"tag:server"} })
		}, []string{"tagged"}, false, false},
		{"a login not allowed here", func(d *discovery, dns string, _ *otherStation) {
			d.node(dns, func(n *auth.TailnetNode) { n.Login = "carol@example.com" })
		}, []string{"login", "carol@example.com"}, false, false},
		{"offline", func(d *discovery, dns string, _ *otherStation) { d.peer(dns).Online = false }, []string{"Tailscale shows", "offline"}, false, false},
		{"no shared API version", func(_ *discovery, _ string, o *otherStation) { o.versions = []int{2} }, []string{"API version", "update"}, true, false},
		{"no stations capability", func(_ *discovery, _ string, o *otherStation) { o.capabilities = []string{"ships"} }, []string{"does not pair stations"}, true, false},
		{"no station-groups capability", func(_ *discovery, _ string, o *otherStation) { o.capabilities = []string{"stations"} }, []string{"does not join a group"}, true, false},
		{"a name the group already has", func(_ *discovery, _ string, o *otherStation) {
			o.identity = map[string]string{"id": stationAID, "name": "station b"}
		}, []string{"another station is already named station b; rename one of them first"}, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDiscovery(t)
			good, _ := d.mac("good")
			bad, o := d.mac("bad")
			c.change(d, bad, o)
			got := d.list()
			wantOnly(t, got, good, bad)
			if e := got[good]; !e.OK || e.Reason != "" {
				t.Errorf("the good Mac: %+v, want ok with no reason", e)
			}
			e := got[bad]
			if e.OK || e.ShortName != "bad" {
				t.Errorf("entry %+v, want it grayed out", e)
			}
			reasons := c.reasons
			if !c.unnamed {
				reasons = append(reasons, bad)
			}
			for _, r := range reasons {
				if !strings.Contains(e.Reason, r) {
					t.Errorf("reason %q does not say %q", e.Reason, r)
				}
			}
			if n := len(o.requests("")); (n > 0) != c.called {
				t.Errorf("the grayed-out Mac got %d requests, want called = %v", n, c.called)
			}
		})
	}
}

func TestDiscoveredSaysTailscaleShowsAnOfflineMacOffline(t *testing.T) {
	d := newDiscovery(t)
	dns, o := d.mac("asleep")
	d.peer(dns).Online = false
	if got, want := d.list()[dns].Reason, "Tailscale shows "+dns+" offline"; got != want {
		t.Errorf("reason %q, want %q", got, want)
	}
	if got := o.requests(""); len(got) != 0 {
		t.Errorf("called an offline Mac: %+v", got)
	}
}

// Whois still names an offline node, so a sleeping station is not offered again.
func TestDiscoveredLeavesOutPairedStations(t *testing.T) {
	for _, online := range []bool{true, false} {
		t.Run(fmt.Sprintf("online=%v", online), func(t *testing.T) {
			d := newDiscovery(t)
			good, _ := d.mac("good")
			paired, o := d.mac("paired")
			d.peer(paired).Online = online
			d.seedStationA("n-paired")
			wantOnly(t, d.list(), good)
			if got := o.requests(""); len(got) != 0 {
				t.Errorf("called a paired station: %+v", got)
			}
		})
	}
}

func TestDiscoveredLeavesOutMachinesThatDoNotAnswerAsAdmiral(t *testing.T) {
	d := newDiscovery(t)
	good, _ := d.mac("good")
	offline := testnet.DroppedURL(t)
	d.urls[d.machine("printer")] = offline
	for short, status := range map[string]int{"nas": http.StatusNotFound, "locked": http.StatusUnauthorized} {
		_, o := d.mac(short)
		o.versionStatus = status
	}
	d.serves(d.machine("router"), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>sign in</html>"))
	}))
	wantOnly(t, d.list(), good)
}

func TestDiscoveredLeavesOutAMacThatDoesNotAnswerBeforeTheDeadline(t *testing.T) {
	d := newDiscovery(t, auth.WithDiscoveryDeadline(500*time.Millisecond))
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	slow := admiral()
	d.serves(d.machine("slow"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		slow.ServeHTTP(w, r)
	}))
	// Registered after the server's Close, so it runs first and Close does not wait on the held request.
	t.Cleanup(func() { close(release) })
	wantOnly(t, d.list())
	<-arrived
}

// Each version answer waits for the other's request, so checking one Mac at a time lists neither.
func TestDiscoveredAsksTheMacsAtTheSameTime(t *testing.T) {
	d := newDiscovery(t)
	var waiting sync.WaitGroup
	waiting.Add(2)
	both := make(chan struct{})
	go func() { waiting.Wait(); close(both) }()
	var names []string
	for _, short := range []string{"one", "two"} {
		dns, o := d.machine(short), admiral()
		var once sync.Once
		d.serves(dns, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			once.Do(waiting.Done)
			select {
			case <-both:
				o.ServeHTTP(w, r)
			case <-r.Context().Done():
			}
		}))
		names = append(names, dns)
	}
	wantOnly(t, d.list(), names...)
}

func TestDiscoveredReadsTheTailnetOnce(t *testing.T) {
	d := newDiscovery(t)
	one, _ := d.mac("one")
	two, _ := d.mac("two")
	wantOnly(t, d.list(), one, two)
	if n := d.reads.Load(); n != 1 {
		t.Errorf("read tailscale status %d times, want once", n)
	}
}

func TestDiscoveredSendsNoTokenAndNoCode(t *testing.T) {
	d := newDiscovery(t)
	d.seedStationA("n-elsewhere")
	_, one := d.mac("one")
	_, two := d.mac("two")
	d.list()
	for _, o := range []*otherStation{one, two} {
		got := o.requests("")
		if len(got) == 0 {
			t.Error("a Mac was listed without being asked its version")
		}
		for _, s := range got {
			if s.method != http.MethodGet || s.path != "/api/v1/version" || s.authorization != "" || s.body != "" {
				t.Errorf("sent %+v, want only a bare GET /api/v1/version", s)
			}
		}
	}
}

func TestDiscoveredLeavesOutANameThatIsNotADNSName(t *testing.T) {
	d := newDiscovery(t)
	good, _ := d.mac("good")
	for _, dns := range []string{"", strings.Repeat("a.", 127) + "net", "bad name.tailnet.ts.net", "evil.ts.net/x", "user@evil.ts.net", "evil.ts.net:80", "bad\x1b[31m.ts.net"} {
		d.machine(fmt.Sprintf("odd%d", len(d.peers)))
		d.peers[len(d.peers)-1].DNSName = dns
	}
	wantOnly(t, d.list(), good)
}

func TestDiscoveredListsAtMost200(t *testing.T) {
	d := newDiscovery(t)
	for i := range 201 {
		d.machine(fmt.Sprintf("m%d", i))
		d.peers[i].Online = false
	}
	if n := len(d.list()); n != 200 {
		t.Errorf("listed %d, want 200", n)
	}
}

func TestDiscoveredRefusesWhenThisMacCannotLook(t *testing.T) {
	cases := []struct {
		name, reason string
		change       func(*discovery)
	}{
		{"Tailscale mode off", "stations pair only over Tailscale", func(d *discovery) { d.setMode(false) }},
		{"a failing tailscale status", "could not read tailscale status", func(d *discovery) { d.peersErr = errors.New("tailscale status timed out") }},
		{"no whois", "cannot ask tailscale", func(d *discovery) {
			d.rig = d.open(d.t, d.t.TempDir(), auth.WithWhois(nil))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDiscovery(t)
			_, o := d.mac("good")
			c.change(d)
			rec := d.get()
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d %s, want 400", rec.Code, rec.Body)
			}
			if got := errorText(t, rec); !strings.Contains(got, c.reason) {
				t.Errorf("reason %q does not say %q", got, c.reason)
			}
			if got := o.requests(""); len(got) != 0 {
				t.Errorf("called a Mac: %+v", got)
			}
		})
	}
}

func TestAddStationRefusesAMacTailscaleShowsOffline(t *testing.T) {
	b := newAdder(t, func(b *adder) { b.peers[0].Online = false })
	b.wantRefusedAdd(b.add("station-a"), "Tailscale shows "+aDNS+" offline")
	if got := b.other.requests(""); len(got) != 0 {
		t.Errorf("called an offline Mac: %+v", got)
	}
}

// heldWhois is discovery over offline machines, so no version call is made, with a whois the test holds.
// The rig is built outside the synctest bubble, whose clock and idea of "all blocked" the hook relies on.
func heldWhois(t *testing.T, machines int, hold func(context.Context) error, extra ...auth.Option) *discovery {
	t.Helper()
	d := newDiscovery(t, append([]auth.Option{auth.WithWhois(func(ctx context.Context, _ string) (auth.TailnetNode, error) {
		return auth.TailnetNode{}, hold(ctx)
	})}, extra...)...)
	for i := range machines {
		d.machine(fmt.Sprintf("m%d", i))
		d.peers[i].Online = false
	}
	return d
}

func untilDone(calls *atomic.Int32) func(context.Context) error {
	return func(ctx context.Context) error {
		calls.Add(1)
		<-ctx.Done()
		return ctx.Err()
	}
}

// It may be a paired station: nobody got to ask.
func TestDiscoveredLeavesOutAMacWhoseWhoisTheDeadlineCut(t *testing.T) {
	var calls atomic.Int32
	d := heldWhois(t, 1, untilDone(&calls), auth.WithDiscoveryDeadline(time.Millisecond))
	synctest.Test(t, func(*testing.T) {
		wantOnly(t, d.list())
	})
	if n := calls.Load(); n != 1 {
		t.Errorf("asked whois %d times, want once", n)
	}
}

func TestDiscoveredChecksAtMost8MacsAtOnce(t *testing.T) {
	var running, peak atomic.Int32
	var release chan struct{}
	d := heldWhois(t, 20, func(context.Context) error {
		n := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		<-release
		return errors.New("whois failed")
	})
	synctest.Test(t, func(*testing.T) {
		release = make(chan struct{})
		done := make(chan int)
		go func() { done <- len(d.list()) }()
		synctest.Wait()
		if n := running.Load(); n != 8 {
			t.Errorf("%d checks in flight, want 8", n)
		}
		close(release)
		if n := <-done; n != 20 {
			t.Errorf("listed %d, want 20", n)
		}
	})
	if n := peak.Load(); n != 8 {
		t.Errorf("at most %d checks ran at once, want 8", n)
	}
}

func TestDiscoveredRunsNoQueuedCheckPastTheDeadline(t *testing.T) {
	var calls atomic.Int32
	d := heldWhois(t, 20, untilDone(&calls))
	synctest.Test(t, func(*testing.T) {
		wantOnly(t, d.list())
	})
	if n := calls.Load(); n != 8 {
		t.Errorf("asked whois %d times, want only the 8 that started in time", n)
	}
}

func TestDiscoveredRefusesACrossSiteRequest(t *testing.T) {
	for site, want := range map[string]int{"cross-site": 403, "same-origin": 200, "none": 200, "": 200} {
		t.Run("Sec-Fetch-Site="+site, func(t *testing.T) {
			d := newDiscovery(t)
			d.mac("good")
			hdr := map[string]string{}
			if site != "" {
				hdr["Sec-Fetch-Site"] = site
			}
			rec := d.do(req{target: "/api/stations/discovered", remote: loopback, host: "127.0.0.1:7420", hdr: hdr})
			if rec.Code != want {
				t.Fatalf("status %d %s, want %d", rec.Code, rec.Body, want)
			}
			if looked := d.reads.Load() > 0; looked != (want == 200) {
				t.Errorf("read tailscale status = %v", looked)
			}
		})
	}
}

func TestDiscoveredWarnsOnAComputerWhoseKeyWillExpireAndStillOffersIt(t *testing.T) {
	d := newDiscovery(t)
	expiring, _ := d.mac("expiring")
	lasting, _ := d.mac("lasting")
	expired, _ := d.mac("expired")
	offline, _ := d.mac("offline")
	d.peer(expiring).KeyExpiry = localNoon(2026, time.March, 3)
	d.peer(expired).KeyExpiry = localNoon(2025, time.December, 1)
	d.peer(offline).KeyExpiry = localNoon(2026, time.March, 3)
	d.peer(offline).Online = false
	got := d.list()
	wantOnly(t, got, expiring, lasting, expired, offline)
	if e, want := got[expiring], keyWarning(expiring, "March 3, 2026"); !e.OK || e.Reason != "" || e.Warning != want {
		t.Errorf("entry %+v, want it offered with the warning %q", e, want)
	}
	var raw struct {
		Discovered []map[string]any `json:"discovered"`
	}
	if rec := d.get(); json.Unmarshal(rec.Body.Bytes(), &raw) != nil {
		t.Fatalf("answer %s", rec.Body)
	}
	for _, e := range raw.Discovered {
		if _, has := e["warning"]; has && e["dnsName"] != expiring {
			t.Errorf("entry %v has a warning", e)
		}
	}
}
