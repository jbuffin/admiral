package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Two stations reach each other through the fake tailnet with the identity a real tailscale serve would add.

// through sends one request to a front with a device token.
func through(t *testing.T, method, url, token, body string, hdr map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(testCtx(t), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := client().Do(req)
	if err != nil {
		failRequest(t, method+" "+url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// pairThrough mints a code on p and redeems it through front, making a device token bound to the front's login.
func pairThrough(t *testing.T, p *tsProc, front string) string {
	t.Helper()
	code, body := p.call(t, http.MethodPost, "/api/v1/pairing-codes")
	var minted struct{ Code string }
	if code != http.StatusOK || json.Unmarshal(body, &minted) != nil {
		t.Fatalf("mint: %d %s", code, body)
	}
	code, body = through(t, http.MethodPost, front+"/api/v1/pair", "", `{"code":"`+minted.Code+`","name":"other station"}`, nil)
	var paired struct{ Token string }
	if code != http.StatusOK || json.Unmarshal(body, &paired) != nil || paired.Token == "" {
		t.Fatalf("redeem through the serve front: %d %s", code, body)
	}
	return paired.Token
}

type versionView struct {
	Capabilities []string `json:"capabilities"`
	Station      struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"station"`
}

func versionThrough(t *testing.T, front string) versionView {
	t.Helper()
	code, body := through(t, http.MethodGet, front+"/api/v1/version", "", "", nil)
	var v versionView
	if code != http.StatusOK || json.Unmarshal(body, &v) != nil {
		t.Errorf("GET /api/v1/version with no token: %d %s", code, body)
	}
	return v
}

// wantVersion reads the version through front; an empty token sends none.
func wantVersion(t *testing.T, front, token string) {
	t.Helper()
	code, body := through(t, http.MethodGet, front+"/api/version", token, "", nil)
	var v struct {
		Version     string `json:"version"`
		APIVersions []int  `json:"api_versions"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.Version == "" || len(v.APIVersions) == 0 {
		t.Errorf("GET /api/version through the front: %d %s", code, body)
	}
}

func wantRefused(t *testing.T, front, token, why string) {
	t.Helper()
	if code, body := through(t, http.MethodGet, front+"/api/remote", token, "", nil); code != http.StatusUnauthorized {
		t.Errorf("%s: %d %s, want 401", why, code, body)
	}
}

// wantWhois checks what the fake in dir says about n against the real CLI's shape.
func wantWhois(t *testing.T, dir, ip string, n tailnetNode) {
	t.Helper()
	got := fakeTSJSON(t, dir, "whois", "--json", ip)
	node, _ := got["Node"].(map[string]any)
	profile, _ := got["UserProfile"].(map[string]any)
	if node == nil || profile == nil {
		t.Fatalf("whois %s has no Node or UserProfile: %v", ip, got)
	}
	if _, ok := got["CapMap"]; !ok {
		t.Errorf("whois %s has no CapMap: %v", ip, got)
	}
	if node["StableID"] != stableID(n) {
		t.Errorf("whois %s StableID = %v, want %s", ip, node["StableID"], stableID(n))
	}
	if node["Name"] != n.dns+"." || !reflect.DeepEqual(node["Addresses"], []any{n.ip + "/32"}) {
		t.Errorf("whois %s Node = %v, want %s. at %s/32", ip, node, n.dns, n.ip)
	}
	login, display := n.login, n.displayName
	tags, hasTags := node["Tags"]
	if n.tagged {
		login, display = "tagged-devices", "Tagged Devices"
		if !reflect.DeepEqual(tags, []any{"tag:server"}) {
			t.Errorf("whois %s Tags = %v, want [tag:server]", ip, tags)
		}
	} else if hasTags {
		t.Errorf("whois %s has Tags %v on an untagged node", ip, tags)
	}
	if _, ok := profile["ID"].(float64); !ok || profile["LoginName"] != login || profile["DisplayName"] != display {
		t.Errorf("whois %s UserProfile = %v, want an ID, %q and %q", ip, profile, login, display)
	}
}

// wantPeer checks that status in from's fake lists other under Peer.
func wantPeer(t *testing.T, from, other *station) {
	t.Helper()
	peers, _ := fakeTSJSON(t, from.rig.dir, "status", "--json")["Peer"].(map[string]any)
	for _, p := range peers {
		m, _ := p.(map[string]any)
		if m["DNSName"] == other.node.dns+"." && reflect.DeepEqual(m["TailscaleIPs"], []any{other.node.ip}) {
			return
		}
	}
	t.Errorf("%s does not list %s at %s as a peer: %v", from.node.dns, other.node.dns, other.node.ip, peers)
}

func TestTwoStationsReadEachOthersVersion(t *testing.T) {
	t.Parallel()
	var socks []string
	// A subtest, so the helper's own cleanups have run when it returns.
	t.Run("journey", func(t *testing.T) {
		a, b := startStations(t, stationSpec{}, stationSpec{})
		if a.node.dns == b.node.dns || a.node.ip == b.node.ip || a.Home == b.Home || a.Port == b.Port || a.rig.dir == b.rig.dir {
			t.Fatalf("the stations share a name, address, home, port or fake dir: %+v %+v", a.node, b.node)
		}
		if a.node.login != tsLogin || b.node.login != tsLogin {
			t.Errorf("logins %q and %q, want %q on both by default", a.node.login, b.node.login, tsLogin)
		}
		for _, s := range []*station{a, b} {
			sock := filepath.Join(s.Home, "tmux.sock")
			socks = append(socks, sock)
			// Fails on a socket path past tmux's limit, and leaves a server the cleanups must end.
			if out, err := exec.Command("tmux", "-S", sock, "-f", "/dev/null", "new-session", "-d", "-s", "held").CombinedOutput(); err != nil {
				t.Fatalf("tmux cannot serve on the station's socket %s: %v: %s", sock, err, out)
			}
		}
		for _, pair := range [][2]*station{{a, b}, {b, a}} {
			caller, other := pair[0], pair[1]
			wantPeer(t, caller, other)
			wantWhois(t, caller.rig.dir, other.node.ip, other.node)

			front := serveFront(t, other.base(), caller.node)
			// The URL needs the serve check to have passed.
			until(t, "the station reporting its tailnet URL", func() bool {
				return other.remote(t, "/api/remote").URL == "https://"+other.node.dns+"/"
			})
			// Checked before any pairing, so no code is spent to learn it.
			wantVersion(t, front, "")
			if v := versionThrough(t, front); !slices.Contains(v.Capabilities, "stations") {
				t.Errorf("capabilities %v, want stations among them", v.Capabilities)
			}
			token := pairThrough(t, other.tsProc, front)
			wantVersion(t, front, token)

			code, body := through(t, http.MethodGet, front+"/api/remote", token, "", nil)
			var v remoteView
			if code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.URL != "https://"+other.node.dns+"/" {
				t.Errorf("GET /api/remote through the front: %d %s, want the URL of %s", code, body, other.node.dns)
			}
		}
	})
	for _, sock := range socks {
		if pids := tmuxOn(sock); pids != "" {
			t.Errorf("tmux %s still on %s after the stations' cleanups", pids, sock)
		}
	}
}

func TestStationRefusesATaggedNodeOrAnotherLogin(t *testing.T) {
	t.Parallel()
	a, b := startStations(t, stationSpec{}, stationSpec{})
	allowed := serveFront(t, b.base(), a.node)
	token := pairThrough(t, b.tsProc, allowed)
	wantVersion(t, allowed, token)

	tagged := tailnetNode{dns: "ci.tailnet-fake.ts.net", ip: "100.64.0.50", login: tsLogin, displayName: "Alice", tagged: true}
	wantRefused(t, serveFront(t, b.base(), tagged), token, "a tagged caller")

	third := tailnetNode{dns: "carol-mac.tailnet-fake.ts.net", ip: "100.64.0.51", login: carol, displayName: "Carol"}
	wantRefused(t, serveFront(t, b.base(), third), token, "a login not on the allowlist")
}

// A station on loopback has no LAN route, so this one starts on the LAN, pairs there and then turns the mode on.
func TestStationRefusesALANPairedToken(t *testing.T) {
	t.Parallel()
	r := newTSRig(t)
	p := r.startDerived(false)
	lanToken := p.pair(t)
	r.writeConfig(true)
	until(t, "the LAN address stops answering", func() bool { return !serves(t, p.lanURL()) })
	loopbackAnswers(t, p, false)

	front := serveFront(t, p.base(), tailnetNode{dns: "laptop.tailnet-fake.ts.net", ip: "100.64.0.52", login: tsLogin, displayName: "Alice"})
	wantVersion(t, front, pairThrough(t, p, front))
	wantRefused(t, front, lanToken, "a LAN-paired token")
}

func TestStationsPairOverTheTailnet(t *testing.T) {
	t.Parallel()
	a, b := startStations(t, stationSpec{}, stationSpec{})
	front := serveFront(t, a.base(), b.node)
	until(t, "the station reporting its tailnet URL", func() bool {
		return a.remote(t, "/api/remote").URL == "https://"+a.node.dns+"/"
	})
	status, body := a.call(t, http.MethodPost, "/api/v1/pairing-codes")
	var minted struct{ Code string }
	if status != http.StatusOK || json.Unmarshal(body, &minted) != nil {
		t.Fatalf("mint: %d %s", status, body)
	}
	const bID = "0123456789abcdef0123456789abcdef"
	redeem, _ := json.Marshal(map[string]any{"code": minted.Code, "station": map[string]string{"id": bID, "name": "Station B"}, "token": "fake-token-station-b"})
	status, body = through(t, http.MethodPost, front+"/api/v1/stations/pair", "", string(redeem), nil)
	var paired struct {
		Token   string
		Station struct{ ID, Name string }
	}
	if status != http.StatusOK || json.Unmarshal(body, &paired) != nil || paired.Token == "" {
		t.Fatalf("station pair through the serve front: %d %s", status, body)
	}
	if want := versionThrough(t, front).Station; paired.Station.ID != want.ID || paired.Station.Name != want.Name || want.ID == "" {
		t.Errorf("paired with %+v, want the identity /api/version gives: %+v", paired.Station, want)
	}
	if status, body := through(t, http.MethodGet, front+"/api/v1/remote", paired.Token, "", nil); status != http.StatusOK {
		t.Errorf("the station token from its own node: %d %s", status, body)
	}

	// The same login on another tailnet node, as a phone holding a copied token would be.
	phone := tailnetNode{dns: "phone.tailnet-fake.ts.net", ip: "100.64.0.53", login: b.node.login, displayName: b.node.displayName}
	putWhois(t, a.rig.dir, phone)
	wantRefused(t, serveFront(t, a.base(), phone), paired.Token, "another node of the same login")

	status, body = a.call(t, http.MethodGet, "/api/v1/stations")
	var list struct {
		Stations []struct{ ID, Name, Login, Node string }
	}
	if status != http.StatusOK || json.Unmarshal(body, &list) != nil || len(list.Stations) != 1 {
		t.Fatalf("GET /api/v1/stations: %d %s, want one station", status, body)
	}
	if got := list.Stations[0]; got.ID != bID || got.Login != b.node.login || strings.TrimSuffix(got.Node, ".") != b.node.dns {
		t.Errorf("station %+v, want B on %s as %s", got, b.node.dns, b.node.login)
	}
}

func TestStationServeFrontStampsTheCallersIdentity(t *testing.T) {
	t.Parallel()
	// The configured logins differ here, so a front or fake that assumes one shared login shows.
	a, b := startStations(t, stationSpec{}, stationSpec{login: bobLogin})
	if a.node.login != tsLogin || b.node.login != bobLogin {
		t.Fatalf("logins %q and %q, want %q and %q", a.node.login, b.node.login, tsLogin, bobLogin)
	}
	tagged := tailnetNode{dns: "ci.tailnet-fake.ts.net", ip: "100.64.0.50", login: tsLogin, displayName: "Alice", tagged: true}
	putWhois(t, a.rig.dir, tagged)

	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen <- r.Clone(r.Context()) }))
	t.Cleanup(upstream.Close)

	forged := map[string]string{
		"Tailscale-User-Login":       "mallory@example.com",
		"Tailscale-User-Name":        "Mallory",
		"Tailscale-User-Profile-Pic": "https://example.com/mallory.png",
		"X-Forwarded-For":            "100.99.99.99",
	}
	for _, from := range []tailnetNode{b.node, tagged} {
		code, body := through(t, http.MethodGet, serveFront(t, upstream.URL, from)+"/api/version?x=1", "fake-token-front", "", forged)
		if code != http.StatusOK {
			t.Fatalf("through the front: %d %s", code, body)
		}
		var got *http.Request
		select {
		case got = <-seen:
		case <-testCtx(t).Done():
			t.Fatal("the front answered without reaching the station")
		}
		if got.URL.RequestURI() != "/api/version?x=1" || got.Header.Get("Authorization") != "Bearer fake-token-front" {
			t.Errorf("upstream got %s with Authorization %q", got.URL.RequestURI(), got.Header.Get("Authorization"))
		}
		if xff := got.Header.Values("X-Forwarded-For"); !reflect.DeepEqual(xff, []string{from.ip}) {
			t.Fatalf("X-Forwarded-For %q, want only %s", xff, from.ip)
		}
		want := map[string]string{}
		if !from.tagged {
			want = map[string]string{"Tailscale-User-Login": from.login, "Tailscale-User-Name": from.displayName}
		}
		identity := map[string]string{}
		for k := range got.Header {
			if strings.HasPrefix(k, "Tailscale-User-") {
				identity[k] = strings.Join(got.Header[k], ",")
			}
		}
		if !reflect.DeepEqual(identity, want) {
			t.Errorf("identity headers for %s: %v, want %v", from.dns, identity, want)
		}
		wantWhois(t, a.rig.dir, got.Header.Get("X-Forwarded-For"), from)
	}
}
