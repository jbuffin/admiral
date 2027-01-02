package e2e

// A ship launched on another station runs there under that station's fleet, and is boarded through the opened one.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type linkOnWire struct {
	Fleets []struct{ Station, Fleet string }
}

// linkedFleets are the links a station lists, each as sorted "station/fleet" pairs.
func linkedFleets(t *testing.T, s *station) ([][]string, string) {
	t.Helper()
	code, body := s.call(t, http.MethodGet, "/api/v1/stations")
	var v struct{ Links []linkOnWire }
	if code != http.StatusOK || json.Unmarshal(body, &v) != nil {
		t.Fatalf("GET /api/v1/stations: %d %s", code, body)
	}
	out := [][]string{}
	for _, l := range v.Links {
		fleets := []string{}
		for _, f := range l.Fleets {
			fleets = append(fleets, f.Station+"/"+f.Fleet)
		}
		slices.Sort(fleets)
		out = append(out, fleets)
	}
	return out, string(body)
}

// fakeStationPath is a PATH with the fake gh on it: the mesh sets PATH for the fake tailscale alone.
func fakeStationPath(t *testing.T) string {
	t.Helper()
	var dirs []string
	for _, d := range []string{"faketailscale", "fakegh"} {
		abs, err := filepath.Abs(filepath.Join("testdata", d))
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, abs)
	}
	return "PATH=" + strings.Join(append(dirs, os.Getenv("PATH")), ":")
}

func TestAShipLaunchedOnAnotherStationRunsThereUnderItsFleet(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	if err := os.WriteFile(wb.cue, []byte("record\nhook working\nwait stop\nevent Stop {}\nwait go\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wb.cloneRoot = wb.mkdir(filepath.Join(wb.work, "clones"))
	gh := wb.newFakeGH()
	path := fakeStationPath(t)
	grace := "ADMIRAL_SHIP_SETTLE_GRACE=1s"
	a, b := startStations(t, stationSpec{world: wa,
		env: func(*station, tailnetNode) []string { return []string{grace} }}, stationSpec{world: wb,
		seed: func(_ *testing.T, home string) {
			wb.home = home
			wb.proveGuard("w")
		},
		env: func(*station, tailnetNode) []string { return []string{path, grace} }})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	// Each Admiral and its tmux live in the station's home, which the tmux helpers must use.
	wa.home, wb.home = a.Home, b.Home
	idA, idB := pairStations(t, a, b)
	nameB := stationName(t, b)
	ships, _, err := wsDialAt(t, a.LocalURL, "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	ships.SetReadLimit(-1)
	eventually(t, "station A being able to ask station B", func() (bool, string) {
		code, body := send(t, http.MethodGet, a.base()+"/api/v1/stations/"+idB+"/launch-orders/station", nil)
		return code == http.StatusOK, body
	})

	launch := func(extra map[string]any) (int, string) {
		t.Helper()
		req := map[string]any{"fleet": "w", "harness": "claude", "skill": noSkill}
		for k, v := range extra {
			req[k] = v
		}
		raw, _ := json.Marshal(req)
		hdr := map[string]string{}
		if req["auto_merge"] == true {
			hdr["X-Admiral-Merge-Token"] = wa.pageMergeToken(t)
		}
		code, body := through(t, http.MethodPost, a.base()+"/api/v1/stations/"+idB+"/ships", "", string(raw), hdr)
		return code, string(body)
	}

	// A launch in B's own fleet crosses nothing. It runs before the crossing launch below, while no link exists.
	code, body := send(t, http.MethodPost, a.base()+"/api/v1/stations/"+idB+"/fleet-launch",
		map[string]any{"fleet": "w", "harness": "claude", "skill": noSkill, "dir": wb.checkout("proj")})
	if code != http.StatusCreated {
		t.Fatalf("launch in station B's fleet through A = %d, want 201: %s", code, body)
	}
	own := decodeShip(t, body)
	wb.record(own.Session)
	wb.mustTmux("has-session", "-t", "="+own.Session)
	for name, s := range map[string]*station{"A": a, "B": b} {
		if got, raw := linkedFleets(t, s); len(got) != 0 {
			t.Errorf("station %s links fleets after a launch in B's fleet: %s", name, raw)
		}
	}
	socketShips(t, ships, "on station A", []string{idB + "/" + own.Session}, nil)

	// Whatever launching fleet or station the browser names, the ship carries the asked fleet and A's own ID.
	code, body = launch(map[string]any{"dir": wb.checkout("proj"), "station_fleet": "w", "link": true,
		"launching_fleet": "forged", "launching_station": idB, "autopilot": true, "auto_merge": true})
	if code != http.StatusCreated {
		t.Fatalf("launch on station B through A = %d, want 201: %s", code, body)
	}
	ship := decodeShip(t, body)
	wb.record(ship.Session)
	wb.mustTmux("has-session", "-t", "="+ship.Session)
	if _, err := wa.tmux("has-session", "-t", "="+ship.Session); err == nil {
		t.Errorf("station A runs a session %s too", ship.Session)
	}
	// The launching station checked its merge token, so station B takes auto_merge without its own, and the relayed switch turns it off.
	autoMergeOnB := func(want bool) func() (bool, string) {
		return func() (bool, string) {
			code, body := send(t, http.MethodGet, wb.in.LocalURL+"/api/ships", nil)
			for _, sh := range decodeShips(t, body) {
				if sh.Session == ship.Session {
					return code == http.StatusOK && sh.AutoMerge == want, body
				}
			}
			return false, body
		}
	}
	eventually(t, "station B running the ship with auto-merge on", autoMergeOnB(true))
	switchPath := a.base() + "/api/v1/stations/" + idB + "/ships/" + ship.Session + "/auto-merge"
	if code, body := send(t, http.MethodPut, switchPath, map[string]any{"on": false}); code != http.StatusForbidden {
		t.Errorf("the relayed auto-merge switch with no merge token = %d %s, want 403", code, body)
	}
	code, raw := through(t, http.MethodPut, switchPath, "", `{"on":false}`, map[string]string{"X-Admiral-Merge-Token": wa.pageMergeToken(t)})
	if code != http.StatusOK {
		t.Fatalf("the relayed auto-merge switch off = %d %s, want 200", code, raw)
	}
	eventually(t, "station B running the ship with auto-merge off", autoMergeOnB(false))
	// The merge method is relayed like the auto-merge switch: A's merge guard first, then B's own answer (this ship is not moored, so B refuses it).
	methodPath := a.base() + "/api/v1/stations/" + idB + "/ships/" + ship.Session + "/merge-method"
	if code, body := send(t, http.MethodPut, methodPath, map[string]any{"method": "squash"}); code != http.StatusForbidden {
		t.Errorf("the relayed merge-method with no merge token = %d %s, want 403", code, body)
	}
	code, raw = through(t, http.MethodPut, methodPath, "", `{"method":"squash"}`, map[string]string{"X-Admiral-Merge-Token": wa.pageMergeToken(t)})
	if code != http.StatusConflict || !strings.Contains(string(raw), "is not moored") {
		t.Errorf("the relayed merge-method on a ship that is not moored = %d %s, want station B's 409 that the ship is not moored", code, raw)
	}
	socketShips(t, ships, "on station A", []string{idB + "/" + own.Session, idB + "/" + ship.Session}, func(m shipsMessage) bool {
		for _, sh := range m.Ships {
			switch sh.Session {
			case ship.Session:
				if sh.LaunchingStation != idA || sh.LaunchingFleet != "w" {
					return false
				}
			case own.Session:
				if sh.LaunchingStation != "" || sh.LaunchingFleet != "" {
					t.Errorf("the ship launched in B's own fleet lists launching %q/%q, want none: it crossed nothing", sh.LaunchingStation, sh.LaunchingFleet)
				}
			}
		}
		return true
	})

	want := []string{idA + "/w", idB + "/w"}
	slices.Sort(want)
	for name, s := range map[string]*station{"A": a, "B": b} {
		eventually(t, "station "+name+" listing the link", func() (bool, string) {
			got, raw := linkedFleets(t, s)
			return len(got) == 1 && slices.Equal(got[0], want), raw
		})
	}

	pane := strings.TrimSpace(wb.mustTmux("display-message", "-p", "-t", "="+ship.Session+":0", "#{pane_id}"))
	wb.paneWriteID(pane, "STARTED-FROM-A\r\n")
	wb.waitCapture(pane, "STARTED-FROM-A")
	c, _, err := bridgeDialAt(t, a.LocalURL, "/ws/v1/stations/"+idB, ship.Session, "", nil, "")
	if err != nil {
		t.Fatalf("boarding the new ship through station A: %v", err)
	}
	c.send(map[string]any{"type": "join", "cols": 100, "rows": 30})
	if j := c.waitJoin(1); !strings.Contains(j.Screen, "STARTED-FROM-A") {
		t.Errorf("the join through station A should hold the ship's screen, got %q", j.Screen)
	}

	code, body = launch(map[string]any{"dir": filepath.Join(wb.work, "no-such-checkout")})
	if code < 400 || code >= 500 || !strings.HasPrefix(errorOf(t, body), nameB+": ") {
		t.Errorf("a launch station B refuses = %d %s, want its 4xx with an error that starts %q", code, body, nameB+": ")
	}

	code, body = launch(map[string]any{"clone": true, "text": issueText("acme/widget")})
	if code != http.StatusCreated {
		t.Fatalf("clone launch on station B through A = %d, want 201: %s", code, body)
	}
	cloned := decodeShip(t, body)
	if want := filepath.Join(wb.cloneRoot, "widget"); cloned.Dir != want {
		t.Errorf("the clone is in %q, want %q under B's clone root", cloned.Dir, want)
	}
	if calls := gh.cloneCalls(); len(calls) != 1 || calls[0].repo != "github.com/acme/widget" {
		t.Errorf("station B's gh was asked to clone %v, want acme/widget once", calls)
	}
	if _, err := os.Lstat(filepath.Join(wa.work, "widget")); !os.IsNotExist(err) {
		t.Errorf("station A has a clone too (%v)", err)
	}

	// The ship ends its turn on station B, and the card in the fleet chat that launched it on A answers it there.
	wb.release(ship.Session, "stop")
	card := wa.waitNeedCard("w", "open", "")
	if c := card.Card; c.Ship != ship.Session || c.Station != idB || c.ItemKind != "stop" || !c.Answerable {
		t.Fatalf("station A's need card = %+v, want an answerable stop card for %s on station %s", c, ship.Session, idB)
	}
	before := wb.stdinOf(ship.Session)
	code, body = send(t, http.MethodPost, a.LocalURL+"/api/chat/w/need-cards/"+card.ID+"/answer", map[string]string{"text": "carry on"})
	if !ok2xx(code) {
		t.Fatalf("answering the card of the ship on station B = %d %s, want 2xx", code, body)
	}
	wb.waitStdin(t, ship.Session, before+"carry on\r")
	wa.waitNeedCard("w", "answered", "chat")

	wb.release(ship.Session, "go")
	eventually(t, "station A's fleet chat holding the sail-off card for the ship on station B", func() (bool, string) {
		cards, body := shipCardsOf(t, a.LocalURL, "w")
		return slices.Contains(cards, cardOnWire{Ship: ship.Session, Result: "sailed_off", Station: idB}), body
	})
	// B's own ship ending shows B's cards are running before the crossed ship's absence from them counts.
	wb.release(own.Session, "stop")
	wb.release(own.Session, "go")
	eventually(t, "station B's fleet chat holding the sail-off card for its own ship", func() (bool, string) {
		cards, body := shipCardsOf(t, b.LocalURL, "w")
		return slices.Contains(cards, cardOnWire{Ship: own.Session, Result: "sailed_off"}), body
	})
	if cards, body := shipCardsOf(t, b.LocalURL, "w"); slices.ContainsFunc(cards, func(c cardOnWire) bool { return c.Ship == ship.Session }) {
		t.Errorf("station B's fleet chat cards the ship another station launched: %s", body)
	}
}

type cardOnWire struct{ Ship, Result, Station string }

func shipCardsOf(t *testing.T, base, fleet string) ([]cardOnWire, string) {
	t.Helper()
	code, body := send(t, http.MethodGet, base+"/api/chat/"+fleet+"/session", nil)
	var v struct {
		Messages []struct {
			Kind string
			Card json.RawMessage
		}
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &v) != nil {
		t.Fatalf("GET /api/chat/%s/session: %d %s", fleet, code, body)
	}
	var out []cardOnWire
	for _, m := range v.Messages {
		var c cardOnWire
		if m.Kind == "ship_card" && json.Unmarshal(m.Card, &c) == nil {
			out = append(out, c)
		}
	}
	return out, string(body)
}

func stationName(t *testing.T, s *station) string {
	t.Helper()
	code, body := s.call(t, http.MethodGet, "/api/version")
	var v versionView
	if code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.Station.Name == "" {
		t.Fatalf("GET /api/version: %d %s", code, body)
	}
	return v.Station.Name
}

func TestAnOrderLaunchedOnAnotherStationLeavesItsSourceAndComesBackWithItsShip(t *testing.T) {
	t.Parallel()
	wa, wb := newWorld(t), newWorld(t)
	a, b := startStations(t, stationSpec{world: wa, seed: func(_ *testing.T, home string) {
		wa.home = home
		wa.stationSources = inFleet("w", wa.ordersSource())
	}}, stationSpec{world: wb})
	wa.in, wb.in = &fleetInst{instance: a.instance}, &fleetInst{instance: b.instance}
	wb.home = b.Home
	idA, idB := pairStations(t, a, b)
	wa.waitSource("orders", "state ok", isOK)
	code, body := wa.srcReq(http.MethodPost, "/orders/orders", map[string]any{"text": "Mend the mainsail"})
	var added struct{ ID string }
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &added) != nil || added.ID == "" {
		t.Fatalf("adding an order on A = %d %s", code, body)
	}
	wa.waitSource("orders", "the added order", func(s sourceJSON) bool { return s.hasOrder(added.ID) })
	ships, _, err := wsDialAt(t, a.LocalURL, "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	ships.SetReadLimit(-1)
	eventually(t, "station A being able to ask station B", func() (bool, string) {
		code, body := send(t, http.MethodGet, a.base()+"/api/v1/stations/"+idB+"/launch-orders/station", nil)
		return code == http.StatusOK, body
	})

	code, body = send(t, http.MethodPost, a.base()+"/api/v1/stations/"+idB+"/ships", map[string]any{"fleet": "w", "harness": "claude",
		"skill": noSkill, "dir": wb.checkout("proj"), "station_fleet": "w", "link": true, "source": "orders", "order_id": added.ID})
	if code != http.StatusCreated {
		t.Fatalf("launching A's order on station B = %d, want 201: %s", code, body)
	}
	ship := decodeShip(t, body)
	wb.record(ship.Session)
	wb.mustTmux("has-session", "-t", "="+ship.Session)

	// The test source drops a stored order when it is told the order launched.
	wa.waitSource("orders", "the launched order gone", func(s sourceJSON) bool { return !s.hasOrder(added.ID) })
	source := wa.stationSources["orders"].(map[string]any)
	plugin := &tplug{t: t, dir: source["settings"].(map[string]any)["flagdir"].(string)}
	if calls := plugin.callsOf("orders.launched"); len(calls) != 1 || calls[0].Params["id"] != added.ID {
		t.Errorf("A's source was told launched %+v, want order %s once", calls, added.ID)
	}
	socketShips(t, ships, "on station A", []string{idB + "/" + ship.Session}, func(m shipsMessage) bool {
		return m.Ships[0].OrderStation == idA
	})
	// A launch in A's own fleet through B is A's own launch of A's order.
	code, body = wa.srcReq(http.MethodPost, "/orders/orders", map[string]any{"text": "Splice the line"})
	var mine struct{ ID string }
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &mine) != nil || mine.ID == "" {
		t.Fatalf("adding a second order on A = %d %s", code, body)
	}
	wa.waitSource("orders", "the second order", func(s sourceJSON) bool { return s.hasOrder(mine.ID) })
	code, raw := send(t, http.MethodPost, b.base()+"/api/v1/stations/"+idA+"/fleet-launch", map[string]any{"fleet": "w", "harness": "claude",
		"skill": noSkill, "dir": wa.checkout("proj"), "source": "orders", "order_id": mine.ID})
	if code != http.StatusCreated {
		t.Fatalf("launching A's order in A's fleet through B = %d, want 201: %s", code, raw)
	}
	own := decodeShip(t, raw)
	wa.record(own.Session)
	wa.mustTmux("has-session", "-t", "="+own.Session)
	wa.waitSource("orders", "the second order gone", func(s sourceJSON) bool { return !s.hasOrder(mine.ID) })

	nameB := stationName(t, b)
	code, raw = send(t, http.MethodPost, a.base()+"/api/v1/stations/"+idB+"/ships", map[string]any{"fleet": "w", "harness": "claude",
		"skill": noSkill, "dir": wb.checkout("proj"), "station_fleet": "w", "source": "orders", "order_id": added.ID})
	if msg := errorOf(t, raw); code != http.StatusConflict || !strings.Contains(msg, nameB) || !strings.Contains(msg, ship.Session) {
		t.Errorf("launching the order again = %d %s, want a 409 naming %s and %s", code, raw, nameB, ship.Session)
	}
}
