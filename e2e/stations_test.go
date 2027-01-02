package e2e

import (
	"encoding/json"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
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
			if v := versionThrough(t, front); !slices.Contains(v.Capabilities, "stations") || !slices.Contains(v.Capabilities, "merge-method") {
				t.Errorf("capabilities %v, want stations and merge-method among them", v.Capabilities)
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

// Station A shows a code, station B types it with `admiral stations add`, and each lists the other.
func TestStationsPairFromTheCommandLine(t *testing.T) {
	t.Parallel()
	named := func(name string) func(*station, tailnetNode) []string {
		return func(*station, tailnetNode) []string { return []string{"ADMIRAL_COMPUTER_NAME_TEST=" + name} }
	}
	var front string // A's tailscale serve, as requests from B pass through it
	a, b := startStations(t, stationSpec{env: named("Station A")}, stationSpec{keyExpiry: time.Date(2099, 3, 3, 12, 0, 0, 0, time.Local), env: func(a *station, self tailnetNode) []string {
		front = serveFront(t, a.base(), self)
		return []string{"ADMIRAL_COMPUTER_NAME_TEST=Station B", "ADMIRAL_STATION_TEST_PEERS=" + a.node.dns + "=" + front}
	}})
	until(t, "the station reporting its tailnet URL", func() bool {
		return a.remote(t, "/api/remote").URL == "https://"+a.node.dns+"/"
	})
	res := a.admiralCLI(t, "pair", "--json")
	var minted struct{ Code string }
	if res.code != 0 || json.Unmarshal([]byte(res.stdout), &minted) != nil || minted.Code == "" {
		t.Fatalf("admiral pair: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	add := func(name string) cliResult {
		return runAdmiralCLIInput(t, b.Home, b.Port, minted.Code+"\n", "stations", "add", name)
	}
	if res := add("no-such-mac"); res.code != 1 || !strings.Contains(res.stderr, "no "+computer.Local()+" named no-such-mac") {
		t.Fatalf("adding a Mac not on the tailnet: exit %d %q, want 1 naming the check", res.code, res.stderr)
	}
	// The same code still works, so the failed check spent nothing.
	res = add("station-a")
	if res.code != 0 || !strings.Contains(res.stdout, "Station A") {
		t.Fatalf("admiral stations add: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	// B reads its own key's expiry from its tailscale status.
	if want := "The Tailscale key of this " + computer.Local() + " expires on March 3, 2099."; !strings.Contains(res.stdout, want) {
		t.Errorf("admiral stations add printed %q, want %q", res.stdout, want)
	}

	type row struct{ ID, Name, Login, Node string }
	type listing struct {
		Self     row
		Stations []row
	}
	list := func(s *station) listing {
		res := s.admiralCLI(t, "stations", "--json")
		var l listing
		if res.code != 0 || json.Unmarshal([]byte(res.stdout), &l) != nil || len(l.Stations) != 1 {
			t.Fatalf("admiral stations --json: exit %d %q %q, want one paired station", res.code, res.stdout, res.stderr)
		}
		return l
	}
	onA, onB := list(a), list(b)
	for _, side := range []struct {
		here        *station
		got         listing
		self, other string
		peer        listing
		node        tailnetNode
	}{{a, onA, "Station A", "Station B", onB, b.node}, {b, onB, "Station B", "Station A", onA, a.node}} {
		want := row{ID: side.peer.Self.ID, Name: side.other, Login: side.node.login, Node: side.node.dns}
		got := side.got.Stations[0]
		got.Node = strings.TrimSuffix(got.Node, ".")
		if got != want || side.got.Self.Name != side.self {
			t.Errorf("%s lists %+v as %q, want %+v", side.self, got, side.got.Self.Name, want)
		}
		out := side.here.admiralCLI(t, "stations")
		if out.code != 0 || !strings.Contains(out.stdout, side.self) || !strings.Contains(out.stdout, side.other) {
			t.Errorf("admiral stations on %s: exit %d %q, want both stations", side.self, out.code, out.stdout)
		}
	}

	// B keeps the token A minted for it.
	raw, err := os.ReadFile(filepath.Join(b.Home, "stations.json"))
	var held struct{ Stations []struct{ PeerToken string } }
	if err != nil || json.Unmarshal(raw, &held) != nil || len(held.Stations) != 1 {
		t.Fatalf("B's station store: %v %s", err, raw)
	}
	token := held.Stations[0].PeerToken
	if status, body := through(t, http.MethodGet, front+"/api/v1/remote", token, "", nil); status != http.StatusOK {
		t.Errorf("the station token from its own node: %d %s", status, body)
	}
	// The same login on another tailnet node, as a phone holding a copied token would be.
	phone := tailnetNode{dns: "phone.tailnet-fake.ts.net", ip: "100.64.0.53", login: b.node.login, displayName: b.node.displayName}
	putWhois(t, a.rig.dir, phone)
	wantRefused(t, serveFront(t, a.base(), phone), token, "another node of the same login")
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

// socketShips reads a browser's ships socket until it lists exactly these "station/session" ships and ok accepts them.
func socketShips(t *testing.T, c *websocket.Conn, what string, want []string, ok func(shipsMessage) bool) {
	t.Helper()
	slices.Sort(want)
	ctx := testCtx(t)
	var last []string
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, fmt.Sprintf("the ships socket %s: want %q, last listed %q", what, want, last), err)
		}
		var m shipsMessage
		if json.Unmarshal(data, &m) != nil || m.Type != "ships" {
			continue
		}
		last = []string{}
		for _, sh := range m.Ships {
			last = append(last, sh.Station+"/"+sh.Session)
		}
		slices.Sort(last)
		if slices.Equal(last, want) && (ok == nil || ok(m)) {
			return
		}
	}
}

// firstShipsWith is the first ships message on c that lists the ship.
func firstShipsWith(t *testing.T, c *websocket.Conn, station, session string) shipsMessage {
	t.Helper()
	ctx := testCtx(t)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, "the ships socket listing "+session, err)
		}
		var m shipsMessage
		if json.Unmarshal(data, &m) == nil && m.Type == "ships" && slices.ContainsFunc(m.Ships, func(sh shipOnStation) bool {
			return sh.Station == station && sh.Session == session
		}) {
			return m
		}
	}
}

type shipsMessage struct {
	Type    string
	Ships   []shipOnStation
	Offline map[string]struct{ Seen, Reason string }
}

type shipOnStation struct {
	Station  string   `json:"station"`
	Session  string   `json:"session"`
	Position *shipPos `json:"position"`
	// OrderStation is the station whose source holds the ship's order.
	OrderStation string `json:"order_station"`
	// LaunchingStation and LaunchingFleet name the fleet that launched a crossed ship, when it is not the one it runs in.
	LaunchingStation string `json:"launching_station"`
	LaunchingFleet   string `json:"launching_fleet"`
}

// pairStations has b add a, and returns both station IDs.
func pairStations(t *testing.T, a, b *station) (idA, idB string) {
	t.Helper()
	until(t, "station A reporting its tailnet URL", func() bool {
		return a.remote(t, "/api/remote").URL == "https://"+a.node.dns+"/"
	})
	res := a.admiralCLI(t, "pair", "--json")
	var minted struct{ Code string }
	if res.code != 0 || json.Unmarshal([]byte(res.stdout), &minted) != nil || minted.Code == "" {
		t.Fatalf("admiral pair: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	if res := runAdmiralCLIInput(t, b.Home, b.Port, minted.Code+"\n", "stations", "add", "station-a"); res.code != 0 {
		t.Fatalf("admiral stations add: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	stationID := func(s *station) string {
		code, body := s.call(t, http.MethodGet, "/api/version")
		var v versionView
		if code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.Station.ID == "" {
			t.Fatalf("GET /api/version: %d %s", code, body)
		}
		return v.Station.ID
	}
	return stationID(a), stationID(b)
}

// seedCampaignCommitment follows a campaign never read yet, so the station keeps its commitment open without GitHub.
func seedCampaignCommitment(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, "chat", "w")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(home, "campaigns.json"): `{"Campaigns":[{"ID":"seeded","URL":"https://github.com/acme/widgets/issues/20","Fleet":"w"}]}`,
		filepath.Join(dir, "ledger.jsonl"):    `{"v":1,"ts":"2026-10-22T10:00:00Z","event":"added","id":"c-seeded","kind":"commitment","text":"work on acme/widgets#20","trigger":{"kind":"campaign","subject":"seeded"},"action":"work","harness":"claude"}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActingThroughOneStationTakesEffectOnTheShipsStation(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	if err := os.WriteFile(wb.cue, []byte("hook working\nwait go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := startStations(t, stationSpec{world: wa}, stationSpec{world: wb, seed: seedCampaignCommitment})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	_, idB := pairStations(t, a, b)
	sh := wb.launch(map[string]any{"fleet": "w", "harness": "claude", "dir": wb.checkout("proj"), "skill": noSkill})
	_, inbox := shipPaths(wb.record(sh.Session))
	seedItem(t, inbox, "q-1", questionItem("q-1", "2026-10-22T10:00:00Z"))
	seedItem(t, inbox, "q-2", questionItem("q-2", "2026-10-22T10:05:00Z"))
	wb.in.waitInbox(t, "q-1", "q-2")
	onB := a.base() + "/api/v1/stations/" + idB

	answer := map[string]any{"answers": map[string]any{
		"1": map[string]any{"choice": "Beta"}, "2": map[string]any{"choice": []string{"X"}}}}
	if code, body := send(t, http.MethodPost, onB+"/inbox/"+sh.Session+"/q-1/answer", answer); code/100 != 2 {
		t.Fatalf("answering station B's item through station A: %d %s", code, body)
	}
	if raw, err := os.ReadFile(filepath.Join(inbox, "q-1.answer.json")); err != nil || !strings.Contains(string(raw), `"Beta"`) {
		t.Errorf("station B's ship got the answer %q (%v), want the choice Beta", raw, err)
	}
	if code, body := send(t, http.MethodPost, onB+"/inbox/"+sh.Session+"/q-2/remove", nil); code/100 != 2 {
		t.Fatalf("removing station B's item through station A: %d %s", code, body)
	}
	wb.in.waitInbox(t)

	// A merge needs A's merge token; B takes it from A, and answers that a live ship is not moored.
	merge := onB + "/ships/" + sh.Session + "/merge"
	if code, body := send(t, http.MethodPost, merge, map[string]any{}); code != http.StatusForbidden {
		t.Errorf("a merge through station A with no merge token: %d %s, want 403", code, body)
	}
	code, body := through(t, http.MethodPost, merge, "", `{}`, map[string]string{"X-Admiral-Merge-Token": wa.pageMergeToken(t)})
	if code != http.StatusConflict || !strings.Contains(string(body), "is not moored") {
		t.Errorf("a merge through station A with its merge token: %d %s, want station B's 409 that the ship is not moored", code, body)
	}

	// B takes A's restart with no page token of its own, and refuses it only because nothing was upgraded.
	code, body = through(t, http.MethodPost, onB+"/update/restart", "", "", map[string]string{"X-Admiral-Merge-Token": wa.pageMergeToken(t)})
	if code != http.StatusConflict || !strings.Contains(string(body), "no_upgrade") {
		t.Errorf("restarting station B through station A: %d %s, want station B's 409 no_upgrade", code, body)
	}

	if code, body := send(t, http.MethodPost, onB+"/ships/"+sh.Session+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stopping station B's ship through station A: %d %s", code, body)
	}
	wb.waitGone(sh.Session, "stopped through station A")

	// Switching a campaign's auto-merge on takes A's merge token too.
	listed := func(want bool) func() (bool, string) {
		return func() (bool, string) {
			code, body := send(t, http.MethodGet, wb.in.LocalURL+"/api/chat/w/commitments", nil)
			var l struct {
				Commitments []struct {
					ID        string `json:"id"`
					AutoMerge bool   `json:"auto_merge"`
				} `json:"commitments"`
			}
			ok := code == http.StatusOK && json.Unmarshal([]byte(body), &l) == nil &&
				len(l.Commitments) == 1 && l.Commitments[0].ID == "c-seeded" && l.Commitments[0].AutoMerge == want
			return ok, body
		}
	}
	eventually(t, "station B listing its campaign commitment with auto-merge off", listed(false))
	autoMerge := onB + "/chat/w/commitments/c-seeded/auto-merge"
	if code, body := send(t, http.MethodPut, autoMerge, map[string]any{"on": true}); code != http.StatusForbidden {
		t.Errorf("auto-merge through station A with no merge token: %d %s, want 403", code, body)
	}
	if ok, got := listed(false)(); !ok {
		t.Errorf("station B after the refused switch: %s, want auto-merge still off", got)
	}
	code, body = through(t, http.MethodPut, autoMerge, "", `{"on":true}`, map[string]string{"X-Admiral-Merge-Token": wa.pageMergeToken(t)})
	if code != http.StatusOK {
		t.Fatalf("auto-merge through station A with its merge token: %d %s, want 200", code, body)
	}
	eventually(t, "station B showing the campaign's auto-merge on", listed(true))
}

func TestStationsListEachOthersShips(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	for _, w := range []*world{wa, wb} {
		cue := "hook working\nwait go\nusage\nexit 0\n"
		if err := os.WriteFile(w.cue, []byte(cue), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	offlineSoon := func(*station, tailnetNode) []string { return []string{"ADMIRAL_STATION_OFFLINE_AFTER=2s"} }
	a, b := startStations(t, stationSpec{world: wa, env: offlineSoon}, stationSpec{world: wb, env: offlineSoon})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}

	idA, idB := pairStations(t, a, b)

	launch := func(w *world, name string) string {
		sh := w.launch(map[string]any{"fleet": "w", "harness": "claude", "dir": w.checkout("proj"), "skill": noSkill})
		w.record(sh.Session)
		t.Logf("launched %s for %s", sh.Session, name)
		return sh.Session
	}
	onA, onB := launch(wa, "station A"), launch(wb, "station B")
	both := []string{idA + "/" + onA, idB + "/" + onB}

	dial := func(in *instance) *websocket.Conn {
		c, _, err := wsDialAt(t, in.LocalURL, "/ws/v1", "", nil, "")
		if err != nil {
			t.Fatalf("websocket dial: %v", err)
		}
		return c
	}
	socketA, socketB := dial(a.instance), dial(b.instance)
	socketA.SetReadLimit(-1)
	socketB.SetReadLimit(-1)
	socketShips(t, socketA, "on station A", slices.Clone(both), nil)
	socketShips(t, socketB, "on station B", slices.Clone(both), nil)

	laterOnB := launch(wb, "station B, later")
	all := append(slices.Clone(both), idB+"/"+laterOnB)
	socketShips(t, socketA, "on station A after a launch on B", slices.Clone(all), nil)
	socketShips(t, socketB, "on station B after its own launch", slices.Clone(all), nil)

	// A position written from A is B's to keep and to tell; A's own ID writes at home.
	for _, move := range []struct {
		station, session string
		to               shipPos
	}{{idB, onB, shipPos{X: 0.25, Y: 0.75}}, {idA, onA, shipPos{X: 0.5, Y: 0.125}}} {
		code, body := send(t, http.MethodPut, a.base()+"/api/v1/stations/"+move.station+"/ships/"+move.session+"/position", move.to)
		if code != http.StatusOK {
			t.Fatalf("PUT position of %s through station A: %d %s", move.session, code, body)
		}
		for name, socket := range map[string]*websocket.Conn{"A": socketA, "B": socketB} {
			socketShips(t, socket, "on station "+name+" after "+move.session+" moved", slices.Clone(all), func(m shipsMessage) bool {
				return slices.ContainsFunc(m.Ships, func(sh shipOnStation) bool {
					return sh.Station == move.station && sh.Session == move.session && sh.Position != nil && *sh.Position == move.to
				})
			})
		}
	}

	// A stopped station's ships stay listed as offline, across a restart of the opened one, until it returns.
	var seen string
	offlineB := func(m shipsMessage) bool {
		off, is := m.Offline[idB]
		seen = off.Seen
		return is && off.Seen != ""
	}
	b.Stop()
	socketShips(t, socketA, "on station A with B stopped", slices.Clone(all), offlineB)
	lastSeen := seen

	a.Stop()
	a.tsProc = a.rig.start(true, false)
	wa.in = &fleetInst{instance: a.instance}
	socketA = dial(a.instance)
	socketA.SetReadLimit(-1)
	// The first list naming B's ship already has B offline.
	first := firstShipsWith(t, socketA, idB, onB)
	if off, is := first.Offline[idB]; !is || off.Seen != lastSeen {
		t.Fatalf("station A restarted lists B's ship with offline %+v, want B last seen at %s", first.Offline, lastSeen)
	}
	// An unchanged list is not sent again, so the full one is read on a new socket.
	socketA = dial(a.instance)
	socketA.SetReadLimit(-1)
	socketShips(t, socketA, "on station A restarted with B still stopped", slices.Clone(all), offlineB)

	b.tsProc = b.rig.start(true, false)
	wb.in = &fleetInst{instance: b.instance}
	socketShips(t, socketA, "on station A with B back", slices.Clone(all), func(m shipsMessage) bool {
		_, is := m.Offline[idB]
		return !is
	})
	socketB = dial(b.instance)
	socketB.SetReadLimit(-1)
	socketShips(t, socketB, "on station B restarted", slices.Clone(all), nil)

	// Usage stays on its station: B counts its ship's, A counts none of it.
	wb.touch(onB, "go")
	wb.waitFleetUsage("w", "claude", usageClaudeTokens, usageClaudeMoney)
	code, body := send(t, http.MethodGet, a.base()+"/api/usage?fleet=w", nil)
	var usage struct {
		Periods map[string]struct {
			Harnesses []struct {
				Tokens map[string]float64 `json:"tokens"`
			} `json:"harnesses"`
		} `json:"periods"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &usage) != nil || len(usage.Periods) == 0 {
		t.Fatalf("station A's usage: %d %s", code, body)
	}
	for period, p := range usage.Periods {
		for _, h := range p.Harnesses {
			for kind, n := range h.Tokens {
				if n != 0 {
					t.Errorf("station A counts %v %s tokens %s, which only station B used: %s", n, kind, period, body)
				}
			}
		}
	}
}

func TestAShipOnAnotherStationIsBoardedThroughTheOpenedOne(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	if err := os.WriteFile(wb.cue, []byte("hook working\nwait go\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := startStations(t, stationSpec{world: wa}, stationSpec{world: wb})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	// B's Admiral and its tmux live in the station's home, which the tmux and CLI helpers must use.
	wb.home = b.Home
	_, idB := pairStations(t, a, b)

	ship, shipPane := wb.crewShip("w", "proj")
	boat := wb.crewBoat(ship.Session, "scout", "claude")
	// B refuses a bridge of a boat it does not list yet.
	wb.waitShip(ship.Session, "B to list the scout boat", func(s apiShip) bool { return slices.Contains(crewNames(s), "scout") })
	shipWin, boatWin := wb.winOf(shipPane), wb.winOf(boat.pane)

	// A holds B's token once it lists B's ship.
	ships, _, err := wsDialAt(t, a.LocalURL, "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	ships.SetReadLimit(-1)
	socketShips(t, ships, "on station A", []string{idB + "/" + ship.Session}, nil)

	// board is a browser of station A on a bridge of B's: no token, and no address of B.
	board := func(rest string, cols, rows int) (*bridgeClient, joinMsg) {
		t.Helper()
		c, resp, err := bridgeDialAt(t, a.LocalURL, "/ws/v1/stations/"+idB, rest, "", nil, "")
		if err != nil {
			status := 0
			if resp != nil {
				status = resp.StatusCode
			}
			t.Fatalf("the bridge of %s through station A was refused with %d: %v", rest, status, err)
		}
		c.send(map[string]any{"type": "join", "cols": cols, "rows": rows})
		return c, c.waitJoin(1)
	}

	wb.paneWriteID(shipPane, "SCREEN-ON-B\r\n")
	wb.waitCapture(shipPane, "SCREEN-ON-B")
	relayed, j := board(ship.Session, 111, 33)
	if !strings.Contains(j.Screen, "SCREEN-ON-B") {
		t.Errorf("the join through station A should hold the ship's screen, got %q", j.Screen)
	}
	relayed.active()
	wb.waitWinSize(shipWin, "111x33")
	relayed.waitSize(0, 111, 33)
	m := relayed.mark()
	wb.paneWriteID(shipPane, "LIVE-ON-B\r\n")
	relayed.waitOutput(m, "LIVE-ON-B")
	relayed.input("typed-through-a")
	wb.waitCapture(shipPane, "typed-through-a")

	// The window follows whichever browser was active last, on B or through A.
	m = relayed.mark()
	direct, _ := wb.joinBridge(t, ship.Session, 97, 29)
	direct.active()
	wb.waitWinSize(shipWin, "97x29")
	relayed.waitSize(m, 97, 29)
	m = direct.mark()
	relayed.active()
	wb.waitWinSize(shipWin, "111x33")
	direct.waitSize(m, 111, 33)
	relayed.resize(113, 35)
	wb.waitWinSize(shipWin, "113x35")
	direct.active()
	wb.waitWinSize(shipWin, "97x29")

	wb.paneWriteID(boat.pane, "SCOUT-SCREEN\r\n")
	wb.waitCapture(boat.pane, "SCOUT-SCREEN")
	scout, j := board(ship.Session+"/crew/scout", 91, 27)
	if !strings.Contains(j.Screen, "SCOUT-SCREEN") {
		t.Errorf("the crew boat's join through station A should hold its screen, got %q", j.Screen)
	}
	scout.active()
	wb.waitWinSize(boatWin, "91x27")
	m = scout.mark()
	wb.paneWriteID(boat.pane, "SCOUT-LIVE\r\n")
	scout.waitOutput(m, "SCOUT-LIVE")
	if got := wb.winSize(shipWin); got != "97x29" {
		t.Errorf("the crew boat's bridge resized the ship's window to %s", got)
	}

	// The conversations of B's ship and boat, followed live on A's socket.
	var option []string
	holdFor(t, "B's ship to record its transcript", func() bool {
		out, err := wb.tmux("display-message", "-p", "-t", "="+ship.Session+":0", "#{@admiral-transcript}")
		option = strings.SplitN(out, " ", 3)
		return err == nil && len(option) == 3
	})
	shipPath := option[2]
	root, err := filepath.EvalSymlinks(wb.userHom)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(shipPath, wb.userHom+"/") && !strings.HasPrefix(shipPath, root+"/") {
		t.Fatalf("B's ship records its transcript at %s, outside the test's home %s", shipPath, wb.userHom)
	}
	if err := os.MkdirAll(filepath.Dir(shipPath), 0o700); err != nil {
		t.Fatal(err)
	}
	boatPath := filepath.Join(filepath.Dir(shipPath), "22222222-2222-4222-8222-222222222222.jsonl")
	appendLines(t, shipPath, userLine("s-1", "ship before the open", nil))
	appendLines(t, boatPath, userLine("b-1", "boat before the open", nil))
	wb.mustTmux("set", "-p", "-t", boat.pane, crewTranscriptOption, boatPath)

	boats := []struct{ crew, path, item string }{
		{"", shipPath, "s-2"},
		{"scout", boatPath, "b-2"},
	}
	for _, c := range boats {
		url := a.LocalURL + "/api/stations/" + idB + "/ships/" + ship.Session
		if c.crew != "" {
			url += "/crew/" + c.crew
		}
		holdFor(t, "the conversation of "+c.path+" to read through station A", func() bool {
			code, body := send(t, http.MethodGet, url+"/conversation", nil)
			var p convPage
			return code == http.StatusOK && json.Unmarshal([]byte(body), &p) == nil && p.State == "ok" && len(p.Items) > 0
		})
	}

	live, _, err := wsDialAt(t, a.LocalURL, "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	live.SetReadLimit(-1)
	for _, c := range boats {
		open := map[string]any{"type": "conversation_open", "ship": ship.Session, "station": idB}
		if c.crew != "" {
			open["crew"] = c.crew
		}
		b, _ := json.Marshal(open)
		if err := live.Write(testCtx(t), websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
		awaitRelayed(t, live, "conversation_opened", idB, ship.Session, c.crew)
		appendLines(t, c.path, userLine(c.item, "appended on B", nil))
		items := awaitRelayed(t, live, "conversation", idB, ship.Session, c.crew)
		if len(items) != 1 || items[0].Text != "appended on B" {
			t.Errorf("station A was pushed %+v for %q, want the one appended item", items, c.crew)
		}
	}
}

func TestAFleetOnAnotherStationIsUsedThroughTheOpenedOne(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	chat := &chatDock{w: wb, t: t, fleet: "w", cfgDir: filepath.Join(wb.userHom, ".claude"), cue: wb.cue}
	if err := os.MkdirAll(filepath.Dir(chat.transcript("t1")), 0o700); err != nil {
		t.Fatal(err)
	}
	chat.writeCue("record", "bracketedpaste", sessionStartCue(chat.transcript("t1"), "startup"), "wait go-work", "hook working", "wait go", "exit 0")
	wb.newFakeGH()
	path := fakeStationPath(t)
	a, b := startStations(t, stationSpec{world: wa}, stationSpec{world: wb,
		env: func(*station, tailnetNode) []string { return []string{path} }})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	wa.home, wb.home = a.Home, b.Home
	_, idB := pairStations(t, a, b)
	eventually(t, "station A being able to ask station B", func() (bool, string) {
		code, body := send(t, http.MethodGet, a.base()+"/api/v1/stations/"+idB+"/launch-orders/station", nil)
		return code == http.StatusOK, body
	})
	ok := func(method, url string, body any) string {
		t.Helper()
		code, got := send(t, method, url, body)
		if code < 200 || code > 299 {
			t.Fatalf("%s %s = %d: %s", method, url, code, got)
		}
		return got
	}
	// Only B has these, so an answer from A's own fleet w would show.
	routine := wb.makeRoutine("w", map[string]any{"name": "Sweep on B", "enabled": false, "when": "0 3 * * *",
		"before_acting": "report_only", "do": map[string]any{"prompt": "sweep"}})
	ok(http.MethodPut, b.base()+"/api/fleets/w/standing-orders", map[string]any{"guidance": "Only station B says this."})
	ok(http.MethodPost, b.base()+"/api/sources", map[string]any{"plugin": "github", "fleet": "w"})
	if body := ok(http.MethodGet, b.base()+"/api/sources", nil); !strings.Contains(body, `"plugin":"github"`) {
		t.Fatalf("station B does not list the source it was given: %s", body)
	}
	through := a.base() + "/api/v1/stations/" + idB

	var listed struct {
		Stations []struct {
			ID      string   `json:"id"`
			Online  bool     `json:"online"`
			Missing []string `json:"missing"`
			Fleets  []struct {
				Key        string `json:"key"`
				Color      string `json:"color"`
				Ink        string `json:"ink"`
				ColorIndex *int   `json:"color_index"`
				CanLaunch  *bool  `json:"can_launch"`
			} `json:"fleets"`
		} `json:"stations"`
	}
	list := ok(http.MethodGet, a.base()+"/api/v1/stations", nil)
	if err := json.Unmarshal([]byte(list), &listed); err != nil || len(listed.Stations) != 1 || listed.Stations[0].ID != idB || !listed.Stations[0].Online {
		t.Fatalf("station A's stations (%v), want B online: %s", err, list)
	}
	if slices.Contains(listed.Stations[0].Missing, "fleet-relay") {
		t.Errorf("station A says B lacks the fleet relay: %s", list)
	}
	hex := regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	fleets := listed.Stations[0].Fleets
	if len(fleets) != 1 || fleets[0].Key != "w" || !hex.MatchString(fleets[0].Color) || !hex.MatchString(fleets[0].Ink) || fleets[0].ColorIndex == nil {
		t.Errorf("station A lists B's fleet without its color: %s", list)
	}
	if len(fleets) != 1 || fleets[0].CanLaunch == nil || !*fleets[0].CanLaunch {
		t.Errorf("station A does not list that B's fleet can launch: %s", list)
	}

	d := pairDevice(t, a)
	deviceStartsChatOnB(d, idB)
	ok(http.MethodPost, through+"/chat/w/messages", map[string]any{"text": "ahoy station B"})
	eventually(t, "B's chat receiving the message", func() (bool, string) {
		in := chat.stdin()
		return strings.Contains(in, "ahoy station B"), fmt.Sprintf("it has %q", in)
	})
	if s := fetchFleetChat(t, a.base(), "w"); s.Running {
		t.Errorf("station A's own chat of fleet w is running: %+v", s)
	}

	ok(http.MethodPost, through+"/fleets/w/routines/"+routine+"/on", nil)
	var onB struct {
		Routines []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"routines"`
	}
	body := ok(http.MethodGet, b.base()+"/api/fleets/w/routines", nil)
	if err := json.Unmarshal([]byte(body), &onB); err != nil || !slices.ContainsFunc(onB.Routines, func(r struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}) bool {
		return r.ID == routine && r.Enabled
	}) {
		t.Errorf("B's routines after turning one on through A (%v): %s", err, body)
	}
	if body := ok(http.MethodGet, a.base()+"/api/fleets/w/routines", nil); strings.Contains(body, "Sweep on B") {
		t.Errorf("station A has B's routine: %s", body)
	}

	if body := ok(http.MethodGet, through+"/fleets/w/standing-orders", nil); !strings.Contains(body, "Only station B says this.") {
		t.Errorf("standing orders read through A = %s, want B's", body)
	}
	if body := ok(http.MethodGet, through+"/sources", nil); !strings.Contains(body, `"plugin":"github"`) {
		t.Errorf("sources read through A = %s, want B's", body)
	}
	if body := ok(http.MethodGet, a.base()+"/api/sources", nil); strings.Contains(body, `"plugin":"github"`) {
		t.Errorf("station A has B's source: %s", body)
	}

	// From here a window on A follows B's fleet live; B itself has no window open.
	live, _, err := wsDialAt(t, a.base(), "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	live.SetReadLimit(-1)
	open, _ := json.Marshal(map[string]any{"type": "fleet_open", "fleet": "w", "station": idB})
	if err := live.Write(testCtx(t), websocket.MessageText, open); err != nil {
		t.Fatal(err)
	}
	awaitFleetPush(t, live, "chat", idB, "a snapshot of B's chat", func(p fleetPush) bool { return p.Fleet == "w" })
	awaitFleetPush(t, live, "fleet_opened", idB, "the open being answered", func(p fleetPush) bool { return p.Fleet == "w" })

	appendLines(t, chat.transcript("t1"), userLine("live-1", "said on station B after the open", nil))
	awaitFleetPush(t, live, "chat", idB, "the line appended on B", func(p fleetPush) bool {
		return p.Fleet == "w" && slices.ContainsFunc(p.Messages, func(m fleetPushMessage) bool { return m.Text == "said on station B after the open" })
	})

	var added struct{ Key string }
	if err := json.Unmarshal([]byte(ok(http.MethodPost, b.base()+"/api/sources", map[string]any{"plugin": "github", "fleet": "w"})), &added); err != nil || added.Key == "" {
		t.Fatalf("adding a source on B answered no key: %+v, %v", added, err)
	}
	awaitFleetPush(t, live, "sources", idB, "the source added on B", func(p fleetPush) bool {
		return slices.ContainsFunc(p.Sources, func(s fleetPushSource) bool { return s.Key == added.Key })
	})

	deviceUsesStationB(d, wb, chat, idB)

	ok(http.MethodPut, b.base()+"/api/fleets/w", map[string]any{"search_roots": []string{}})
	eventually(t, "station A listing that B's fleet without search roots cannot launch", func() (bool, string) {
		list = ok(http.MethodGet, a.base()+"/api/v1/stations", nil)
		err := json.Unmarshal([]byte(list), &listed)
		return err == nil && len(listed.Stations) == 1 && len(listed.Stations[0].Fleets) == 1 &&
			listed.Stations[0].Fleets[0].CanLaunch != nil && !*listed.Stations[0].Fleets[0].CanLaunch, list
	})
}

type fleetPushMessage struct{ Kind, Text string }

type fleetPushSource struct{ Key, Fleet string }

type fleetPush struct {
	Type, Station, Fleet, State string
	Messages                    []fleetPushMessage
	Sources                     []fleetPushSource
}

// awaitFleetPush reads past the socket's other messages to a typ from station that matches.
func awaitFleetPush(t *testing.T, c *websocket.Conn, typ, station, what string, match func(fleetPush) bool) {
	t.Helper()
	ctx := testCtx(t)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, "a pushed "+typ+": "+what, err)
		}
		var p fleetPush
		if json.Unmarshal(data, &p) == nil && p.Type == typ && p.Station == station && match(p) {
			return
		}
	}
}

// awaitRelayed reads past the socket's other messages to the next conversation message, which must be this one.
func awaitRelayed(t *testing.T, c *websocket.Conn, typ, station, ship, crew string) []convItem {
	t.Helper()
	ctx := testCtx(t)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, "a relayed "+typ+" of "+ship+" "+crew, err)
		}
		var m struct {
			Type, Station, Ship, Crew string
			Items                     []convItem
		}
		if json.Unmarshal(data, &m) != nil || (m.Type != "conversation" && m.Type != "conversation_opened") {
			continue
		}
		if m.Type != typ || m.Station != station || m.Ship != ship || m.Crew != crew {
			t.Fatalf("station A was sent %s of %s %q from station %q, want %s of %s %q from %s", m.Type, m.Ship, m.Crew, m.Station, typ, ship, crew, station)
		}
		return m.Items
	}
}

// socketUntil reads a browser's socket until accept takes a message of this type.
func socketUntil(t *testing.T, c *websocket.Conn, what, typ string, accept func([]byte) bool) {
	t.Helper()
	ctx := testCtx(t)
	var last []byte
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, fmt.Sprintf("the socket %s: last %s message %s", what, typ, last), err)
		}
		var m struct{ Type string }
		if json.Unmarshal(data, &m) != nil || m.Type != typ {
			continue
		}
		if last = data; accept(data) {
			return
		}
	}
}

func TestStationsShareOneInboxAndAttentionCount(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	for _, w := range []*world{wa, wb} {
		if err := os.WriteFile(w.cue, []byte("hook working\nwait go\nexit 0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, b := startStations(t, stationSpec{world: wa}, stationSpec{world: wb})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}

	until(t, "station A reporting its tailnet URL", func() bool {
		return a.remote(t, "/api/remote").URL == "https://"+a.node.dns+"/"
	})
	res := a.admiralCLI(t, "pair", "--json")
	var minted struct{ Code string }
	if res.code != 0 || json.Unmarshal([]byte(res.stdout), &minted) != nil || minted.Code == "" {
		t.Fatalf("admiral pair: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	if res := runAdmiralCLIInput(t, b.Home, b.Port, minted.Code+"\n", "stations", "add", "station-a"); res.code != 0 {
		t.Fatalf("admiral stations add: exit %d %q %q", res.code, res.stdout, res.stderr)
	}
	code, body := b.call(t, http.MethodGet, "/api/version")
	var v versionView
	if code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.Station.ID == "" {
		t.Fatalf("GET /api/version: %d %s", code, body)
	}
	idB := v.Station.ID

	// raise writes a question as a ship does, into its own inbox directory.
	raise := func(w *world, id string) {
		sh := w.launch(map[string]any{"fleet": "w", "harness": "claude", "dir": w.checkout("proj"), "skill": noSkill})
		_, dir := shipPaths(w.record(sh.Session))
		seedItem(t, dir, id, questionItem(id, "2026-10-22T10:00:00Z"))
		// Listed by its own station first, so a later timeout is the relay's.
		w.in.waitInbox(t, id)
	}
	dial := func(in *instance) *websocket.Conn {
		c, _, err := wsDialAt(t, in.LocalURL, "/ws/v1", "", nil, "")
		if err != nil {
			t.Fatalf("websocket dial: %v", err)
		}
		c.SetReadLimit(-1)
		return c
	}
	itemsA := dial(a.instance)
	raise(wb, "from-b")
	socketUntil(t, itemsA, "on station A", "inbox", func(data []byte) bool {
		var m struct {
			Items []struct{ ID, Station string }
		}
		return json.Unmarshal(data, &m) == nil && slices.ContainsFunc(m.Items, func(it struct{ ID, Station string }) bool {
			return it.ID == "from-b" && it.Station == idB
		})
	})
	raise(wa, "from-a")
	for name, in := range map[string]*instance{"A": a.instance, "B": b.instance} {
		socketUntil(t, dial(in), "on station "+name, "attention", func(data []byte) bool {
			var m struct{ Count int }
			return json.Unmarshal(data, &m) == nil && m.Count == 2
		})
	}
}

func TestAnOfflineStationsInboxItemsStayListedAndLeaveTheCount(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	for _, w := range []*world{wa, wb} {
		if err := os.WriteFile(w.cue, []byte("hook working\nwait go\nexit 0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	offlineSoon := func(*station, tailnetNode) []string { return []string{"ADMIRAL_STATION_OFFLINE_AFTER=2s"} }
	a, b := startStations(t, stationSpec{world: wa, env: offlineSoon}, stationSpec{world: wb, env: offlineSoon})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	_, idB := pairStations(t, a, b)

	raise := func(w *world, id string) {
		sh := w.launch(map[string]any{"fleet": "w", "harness": "claude", "dir": w.checkout("proj"), "skill": noSkill})
		_, dir := shipPaths(w.record(sh.Session))
		seedItem(t, dir, id, questionItem(id, "2026-10-22T10:00:00Z"))
		w.in.waitInbox(t, id)
	}
	dial := func() *websocket.Conn {
		c, _, err := wsDialAt(t, a.instance.LocalURL, "/ws/v1", "", nil, "")
		if err != nil {
			t.Fatalf("websocket dial: %v", err)
		}
		c.SetReadLimit(-1)
		return c
	}
	raise(wb, "from-b")
	raise(wa, "from-a")
	socketA := dial()
	socketUntil(t, socketA, "on station A with both items", "attention", func(data []byte) bool {
		var m struct{ Count int }
		return json.Unmarshal(data, &m) == nil && m.Count == 2
	})

	b.Stop()
	socketUntil(t, socketA, "on station A with B stopped", "ships", func(data []byte) bool {
		var m shipsMessage
		if json.Unmarshal(data, &m) != nil {
			return false
		}
		_, offline := m.Offline[idB]
		return offline
	})

	// A message is not sent again under the same key, so each check reads a new socket; the first inbox it gets is the
	// current one.
	fresh := dial()
	var data []byte
	for ctx := testCtx(t); !strings.Contains(string(data), `"type":"inbox"`); {
		var err error
		if _, data, err = fresh.Read(ctx); err != nil {
			failRequest(t, "the inbox on station A with B offline", err)
		}
	}
	var inboxMsg struct {
		Items []struct{ ID, Station string }
	}
	if json.Unmarshal(data, &inboxMsg) != nil || !slices.ContainsFunc(inboxMsg.Items, func(it struct{ ID, Station string }) bool {
		return it.ID == "from-b" && it.Station == idB
	}) {
		t.Errorf("station A lists %s with B offline, want B's from-b still there", data)
	}
	socketUntil(t, dial(), "on station A with B offline", "attention", func(data []byte) bool {
		var m struct{ Count int }
		return json.Unmarshal(data, &m) == nil && m.Count == 1
	})
}
