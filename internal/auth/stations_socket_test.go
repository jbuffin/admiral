package auth_test

// Which sockets a station's token may open, and when they close.

import (
	"cmp"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/station"
)

// stationUpgrade asks for a WebSocket with token, from the tailnet address xff.
func stationUpgrade(t *testing.T, g *rig, path, token, xff string) *httptest.ResponseRecorder {
	t.Helper()
	r := tailReq(alice)
	r.target = path
	r.hdr["Authorization"] = "Bearer " + token
	r.hdr["X-Forwarded-For"] = xff
	r.hdr["Upgrade"] = "websocket"
	r.hdr["Connection"] = "Upgrade"
	return g.do(r)
}

func TestAStationTokenOpensTheShipsAndBridgeSocketsAndNoOther(t *testing.T) {
	g, net := newStationRig(t)
	token := g.pairStation()
	upgrade := func(path, token, xff string) *httptest.ResponseRecorder {
		t.Helper()
		return stationUpgrade(t, g, path, token, xff)
	}
	for _, path := range []string{"/ws", "/ws/v1",
		"/ws/bridge/saltpaw", "/ws/v1/bridge/saltpaw",
		"/ws/bridge/saltpaw/crew/lookout", "/ws/v1/bridge/saltpaw/crew/lookout"} {
		if rec := upgrade(path, token, stationBIP); rec.Code != 200 || rec.Body.String() != "station="+stationBID+" device=" {
			t.Errorf("upgrade %s: %d %q, want it let through as station B", path, rec.Code, rec.Body)
		}
	}
	refused := []string{"/ws/other", "/ws%2Fv1", "/ws/../ws", "/x",
		"/ws/bridge", "/ws/bridge/", "/ws/v1/bridge/", "/ws/bridge/saltpaw/", "/ws/bridge/saltpaw/extra",
		"/ws/bridge/saltpaw/crew", "/ws/bridge/saltpaw/crew/", "/ws/bridge/saltpaw/crew/lookout/extra",
		"/ws/v1/v1/bridge/saltpaw",
		"/ws/bridge/.", "/ws/bridge/..", "/ws/bridge/./crew/lookout", "/ws/v1/bridge/../crew/lookout",
		"/ws/bridge/saltpaw/crew/.", "/ws/v1/bridge/saltpaw/crew/..",
		"/ws/bridge/saltpaw%2Fcrew%2Flookout", "/ws/v1/bridge%2Fsaltpaw", "/ws/bridge/%5Fsetup",
		"/ws/stations/" + stationBID + "/bridge/saltpaw", "/ws/v1/stations/" + stationBID + "/bridge/saltpaw",
		"/ws/v1/stations/" + stationBID + "/bridge/saltpaw/crew/lookout"}
	// The stand-ins are shells on this station, not ships.
	for _, name := range []string{"_setup", "_chat", "_chat-w", "_setup/crew/lookout"} {
		refused = append(refused, "/ws/bridge/"+name, "/ws/v1/bridge/"+name)
	}
	for _, path := range refused {
		if rec := upgrade(path, token, stationBIP); rec.Code != 401 {
			t.Errorf("upgrade %s: %d, want 401", path, rec.Code)
		}
	}
	net.set("100.64.0.77", auth.TailnetNode{StableID: "nPhone", Name: nodeB.Name, Login: alice})
	for _, path := range []string{"/ws", "/ws/v1/bridge/saltpaw"} {
		if rec := upgrade(path, token, "100.64.0.77"); rec.Code != 401 {
			t.Errorf("%s from another node: %d, want 401", path, rec.Code)
		}
		if rec := upgrade(path, "fake-token-unknown", stationBIP); rec.Code != 401 {
			t.Errorf("%s with an unknown token: %d, want 401", path, rec.Code)
		}
	}
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/ws", "/ws/v1/bridge/saltpaw"} {
		if rec := upgrade(path, token, stationBIP); rec.Code != 401 {
			t.Errorf("%s with a removed station's token: %d, want 401", path, rec.Code)
		}
	}
}

func TestAStationTokenOpensAFleetsChatBridgeSocketAndNoOtherStandIn(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	for _, path := range []string{"/ws/chat/w/bridge", "/ws/v1/chat/w/bridge", "/ws/v1/chat/my-fleet_2/bridge"} {
		if rec := stationUpgrade(t, g, path, token, stationBIP); rec.Code != 200 || rec.Body.String() != "station="+stationBID+" device=" {
			t.Errorf("upgrade %s: %d %q, want it let through as station B", path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{
		"/ws/chat/bridge", "/ws/chat//bridge", "/ws/chat/w", "/ws/chat/w/", "/ws/chat/w/bridge/", "/ws/chat/w/bridge/extra",
		"/ws/chat/w/bridge/crew/x", "/ws/chat/w/crew/x", "/ws/chat/w/other", "/ws/chat/w.x/bridge", "/ws/chat/./bridge",
		"/ws/chat/../bridge", "/ws/v1/chat/../bridge", "/ws/chat/w%2Fx/bridge", "/ws/chat/w%20x/bridge", "/ws/chat/w%2Ebridge",
		"/ws/v1/v1/chat/w/bridge", "/ws/chat", "/ws/chats/w/bridge",
		"/ws/stations/" + stationBID + "/chat/w/bridge", "/ws/v1/stations/" + stationBID + "/chat/w/bridge",
		"/ws/bridge/_chat-w", "/ws/v1/bridge/_chat-w", "/ws/v1/bridge/_chat", "/ws/v1/bridge/_setup",
		"/ws/v1/bridge/_chat-w/crew/x", "/ws/v1/bridge/_setup/crew/x", "/ws/v1/bridge/_other",
	} {
		if rec := stationUpgrade(t, g, path, token, stationBIP); rec.Code != 401 {
			t.Errorf("upgrade %s: %d %q, want 401", path, rec.Code, rec.Body)
		}
	}
	// The path is for a station's token alone: another node, an unknown token and a removed station get nothing.
	if rec := stationUpgrade(t, g, "/ws/v1/chat/w/bridge", "fake-token-unknown", stationBIP); rec.Code != 401 {
		t.Errorf("an unknown token: %d, want 401", rec.Code)
	}
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if rec := stationUpgrade(t, g, "/ws/v1/chat/w/bridge", token, stationBIP); rec.Code != 401 {
		t.Errorf("a removed station's token: %d, want 401", rec.Code)
	}
}

func TestRemovingAStationClosesTheChatBridgeSocketItOpened(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	chat, _ := socketServer(t, g.a)(token, stationBIP, "/ws/v1/chat/w/bridge")
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	wantClosed(t, chat, "a fleet's chat bridge socket after removal")
}

func TestADeviceTokenStillOpensTheStandInBridges(t *testing.T) {
	g := newRig(t)
	g.allow(alice)
	token := g.pairTail(alice)
	for _, path := range []string{"/ws/v1/bridge/_setup", "/ws/v1/bridge/_chat", "/ws/v1/bridge/_chat-w", "/ws/v1/bridge/saltpaw"} {
		if rec := stationUpgrade(t, g, path, token, "100.64.0.9"); rec.Code != 200 {
			t.Errorf("a device's upgrade of %s: %d %q, want it let through", path, rec.Code, rec.Body)
		}
	}
}

const (
	stationCID = "00112233445566778899aabbccddeeff"
	stationCIP = "100.64.0.33"
)

// socketServer serves the ships socket behind the guard: it names the station it was opened as, then echoes.
func socketServer(t *testing.T, a *auth.Auth) func(token, xff string, path ...string) (*websocket.Conn, string) {
	t.Helper()
	mux := http.NewServeMux()
	serve := func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		sid, _ := auth.StationID(r)
		msg := []byte(sid)
		for {
			if c.Write(r.Context(), websocket.MessageText, msg) != nil {
				return
			}
			if _, msg, err = c.Read(r.Context()); err != nil {
				return
			}
		}
	}
	mux.HandleFunc("/ws", serve)
	mux.HandleFunc("/ws/", serve)
	guarded := a.Middleware(mux)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr, r.Host = loopback, tsHost
		guarded.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return func(token, xff string, path ...string) (*websocket.Conn, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+cmp.Or(strings.Join(path, ""), "/ws"), &websocket.DialOptions{HTTPHeader: http.Header{
			"Authorization": {"Bearer " + token}, "Tailscale-User-Login": {alice}, "X-Forwarded-For": {xff}}})
		if err != nil {
			t.Fatalf("opening the socket: %v", err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		_, who, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read the first message: %v", err)
		}
		return c, string(who)
	}
}

func wantClosed(t *testing.T, c *websocket.Conn, why string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Errorf("%s: the socket should close at once, got %v", why, err)
	}
}

func wantOpen(t *testing.T, c *websocket.Conn, why string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte("still here")); err != nil {
		t.Fatalf("%s: %v", why, err)
	}
	if _, got, err := c.Read(ctx); err != nil || string(got) != "still here" {
		t.Errorf("%s: the socket should stay open, got %q %v", why, got, err)
	}
}

func TestRemovingOrPairingAStationAgainClosesTheSocketsItsOldTokenOpened(t *testing.T) {
	g, net := newStationRig(t)
	token := g.pairStation()
	nodeC := auth.TailnetNode{StableID: "nStationC", Name: "station-c.tailnet.ts.net", Login: alice}
	net.set(stationCIP, nodeC)
	if err := g.a.AddStation(auth.NewStation{Station: station.Identity{ID: stationCID, Name: "Station C"}, Node: nodeC,
		Token: "fake-token-for-c", PeerToken: "fake-token-from-c"}); err != nil {
		t.Fatal(err)
	}
	dial := socketServer(t, g.a)
	other, _ := dial("fake-token-for-c", stationCIP)
	first, who := dial(token, stationBIP)
	second, _ := dial(token, stationBIP)
	if who != stationBID {
		t.Errorf("the socket's request names station %q, want %s", who, stationBID)
	}

	if err := g.a.AddStation(auth.NewStation{Station: station.Identity{ID: stationBID, Name: "Station B"}, Node: nodeB,
		Token: "fake-token-for-b-again", PeerToken: fakeTokenStationB}); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, first, "after pairing again")
	wantClosed(t, second, "after pairing again")
	wantOpen(t, other, "another station's socket after B paired again")

	renewed, _ := dial("fake-token-for-b-again", stationBIP)
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	wantClosed(t, renewed, "after removal")
	wantOpen(t, other, "another station's socket after B was removed")
}

func TestRemovingAStationClosesTheBridgeSocketsItOpened(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	dial := socketServer(t, g.a)
	ship, _ := dial(token, stationBIP, "/ws/v1/bridge/saltpaw")
	boat, _ := dial(token, stationBIP, "/ws/v1/bridge/saltpaw/crew/lookout")
	if rec := g.local("DELETE", "/api/stations/"+stationBID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	wantClosed(t, ship, "a ship's bridge after removal")
	wantClosed(t, boat, "a crew boat's bridge after removal")
}

func TestRevokingRemoteAccessClosesStationSockets(t *testing.T) {
	for name, revoke := range map[string]func(*rig){
		"the mode turned off":              func(g *rig) { g.setMode(false) },
		"the login left off the allowlist": func(g *rig) { g.allow("bob@example.com") },
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := newStationRig(t)
			token := g.pairStation()
			c, _ := socketServer(t, g.a)(token, stationBIP)
			g.a.EnforceRemote()
			wantOpen(t, c, "while the station is still allowed")
			revoke(g)
			g.a.EnforceRemote()
			wantClosed(t, c, name)
		})
	}
}

func TestAStationSocketRevokedWhileItsWhoisRunsIsRefused(t *testing.T) {
	for name, revoke := range map[string]func(*rig){
		"the mode turned off":              func(g *rig) { g.setMode(false) },
		"the login left off the allowlist": func(g *rig) { g.allow("bob@example.com") },
	} {
		t.Run(name, func(t *testing.T) {
			g, net := newStationRig(t)
			token := g.pairStation()
			// Revoked mid-request: EnforceRemote runs while the socket is not yet tracked.
			net.during = func() {
				revoke(g)
				g.a.EnforceRemote()
			}
			r := tailReq(alice)
			r.target = "/ws"
			r.hdr["Authorization"] = "Bearer " + token
			r.hdr["X-Forwarded-For"] = stationBIP
			r.hdr["Upgrade"] = "websocket"
			r.hdr["Connection"] = "Upgrade"
			if rec := g.do(r); rec.Code != 401 {
				t.Errorf("%s during whois: %d %q, want 401", name, rec.Code, rec.Body)
			}
		})
	}
}

func TestADeviceSocketRevokedAfterItsRouteWasReadIsRefused(t *testing.T) {
	g := newRig(t)
	g.allow(alice)
	r := tailReq(alice)
	r.target = "/ws"
	r.hdr["Authorization"] = "Bearer " + g.pairTail(alice)
	r.hdr["Upgrade"] = "websocket"
	r.hdr["Connection"] = "Upgrade"
	if rec := g.do(r); rec.Code != 200 {
		t.Fatalf("while allowed: %d %s", rec.Code, rec.Body)
	}
	g.remote.onRead = func() {
		g.setMode(false)
		g.a.EnforceRemote()
	}
	if rec := g.do(r); rec.Code != 401 {
		t.Errorf("the mode turned off mid-request: %d %q, want 401", rec.Code, rec.Body)
	}
}

func TestSigningOutAllDevicesLeavesAStationSocketOpen(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	dial := socketServer(t, g.a)
	station, _ := dial(token, stationBIP)
	device, _ := dial(g.pairTail(alice), "100.64.0.9")
	if rec := g.local("DELETE", "/api/devices", ""); rec.Code != 204 {
		t.Fatalf("sign out all devices: %d %s", rec.Code, rec.Body)
	}
	wantClosed(t, device, "a device after signing out all devices")
	wantOpen(t, station, "a station after signing out all devices")
}

func TestAnUpgradeNamingWebSocketAmongOtherProtocolsIsStillAWebSocket(t *testing.T) {
	g, _ := newStationRig(t)
	token := g.pairStation()
	r := tailReq(alice)
	r.target = "/ws/other"
	r.hdr["Authorization"] = "Bearer " + token
	r.hdr["X-Forwarded-For"] = stationBIP
	r.hdr["Upgrade"] = "h2c, WebSocket"
	r.hdr["Connection"] = "Upgrade"
	if rec := g.do(r); rec.Code != 401 {
		t.Errorf("a station's upgrade of another socket: %d, want 401", rec.Code)
	}
}
