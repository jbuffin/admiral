package ships

// Which sockets and reads list other stations' ships beside this Admiral's own.

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/state"
)

const (
	thisStation  = "0123456789abcdef0123456789abcdef"
	otherStation = "fedcba9876543210fedcba9876543210"
)

type stationList struct {
	mu    sync.Mutex
	ships []json.RawMessage
}

func (l *stationList) get() []json.RawMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ships)
}

// set holds one ship per session of the other station.
func (l *stationList) set(sessions ...string) {
	var ships []json.RawMessage
	for _, session := range sessions {
		ships = append(ships, json.RawMessage(`{"session":"`+session+`","station":"`+otherStation+`","position":{"x":0.9,"y":0.8}}`))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ships = ships
}

// dialer opens a ships socket; the call returns the reader of its next ships message.
type dialer func(path, station string) func() []map[string]any

// raw is dialer with the whole message, by top-level key.
type rawDialer func(path, station string) func() map[string]json.RawMessage

type dialers struct {
	ships dialer
	raw   rawDialer
}

func mergeFixture(t *testing.T) (*mooredFixture, *stationList, dialers) {
	t.Helper()
	f := mooredService(t, nil)
	f.s.StationID = thisStation
	f.moor(t, "Saltpaw", "work", prSeven)
	other := &stationList{}
	f.s.StationShips = other.get

	srv := httptest.NewServer((&server.Server{Hub: f.s.Hub, Modules: []server.Module{f.s},
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	// dial returns the reader of the socket's next ships message.
	raw := func(path, station string) func() map[string]json.RawMessage {
		header := http.Header{}
		if station != "" {
			header.Set("X-Test-Station", station)
		}
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path,
			&websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		conn.SetReadLimit(-1)
		return func() map[string]json.RawMessage {
			t.Helper()
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					t.Fatalf("no ships message: %v", err)
				}
				var m map[string]json.RawMessage
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				if string(m["type"]) == `"ships"` {
					return m
				}
			}
		}
	}
	ships := func(path, station string) func() []map[string]any {
		next := raw(path, station)
		return func() []map[string]any {
			t.Helper()
			var list []map[string]any
			if err := json.Unmarshal(next()["ships"], &list); err != nil {
				t.Fatal(err)
			}
			return list
		}
	}
	return f, other, dialers{ships, raw}
}

func listed(ships []map[string]any) []string {
	out := []string{}
	for _, sh := range ships {
		station, _ := sh["station"].(string)
		session, _ := sh["session"].(string)
		out = append(out, station+"/"+session)
	}
	slices.Sort(out)
	return out
}

func TestABrowserSocketListsEveryStationsShips(t *testing.T) {
	t.Parallel()
	f, other, dial := mergeFixture(t)
	f.s.State.SetPosition("saltpaw", state.Position{X: 0.1, Y: 0.2})
	other.set("saltpaw") // the same session name as the local ship
	next := dial.ships("/ws/v1", "")

	got := next()
	want := []string{thisStation + "/saltpaw", otherStation + "/saltpaw"}
	if !slices.Equal(listed(got), want) {
		t.Fatalf("on connect the socket lists %q, want %q", listed(got), want)
	}
	for _, sh := range got {
		if sh["station"] != otherStation {
			continue
		}
		position, _ := sh["position"].(map[string]any)
		if position["x"] != 0.9 || position["y"] != 0.8 {
			t.Errorf("the other station's ship is at %v, want where its station says", sh["position"])
		}
	}

	other.set("saltpaw", "marlin")
	f.s.StationShipsChanged()
	want = []string{thisStation + "/saltpaw", otherStation + "/marlin", otherStation + "/saltpaw"}
	if got := listed(next()); !slices.Equal(got, want) {
		t.Errorf("after the station's list changed the socket lists %q, want %q", got, want)
	}

	other.set()
	f.s.StationShipsChanged()
	want = []string{thisStation + "/saltpaw"}
	if got := listed(next()); !slices.Equal(got, want) {
		t.Errorf("after the station's ships went the socket lists %q, want %q", got, want)
	}
}

func TestStationSocketsAndLocalReadsStayLocalWhileBrowsersSeeEveryStation(t *testing.T) {
	t.Parallel()
	f, other, dial := mergeFixture(t)
	other.set("marlin")
	browser, station := dial.ships("/ws/v1", ""), dial.ships("/ws/v1", otherStation)
	local := []string{thisStation + "/saltpaw"}

	merged := []string{thisStation + "/saltpaw", otherStation + "/marlin"}
	if got := listed(browser()); !slices.Equal(got, merged) {
		t.Fatalf("the browser socket lists %q, want %q", got, merged)
	}
	if got := listed(station()); !slices.Equal(got, local) {
		t.Errorf("a station socket lists %q, want %q", got, local)
	}

	f.moor(t, "Dory", "work", prSeven)
	f.s.mooredMu.Lock()
	f.s.mooredLoaded = false // the records are read once; read Dory's too
	f.s.mooredMu.Unlock()
	f.s.broadcast()
	local = []string{thisStation + "/dory", thisStation + "/saltpaw"}
	if got := listed(station()); !slices.Equal(got, local) {
		t.Errorf("after a change a station socket lists %q, want %q", got, local)
	}
	merged = []string{thisStation + "/dory", thisStation + "/saltpaw", otherStation + "/marlin"}
	if got := listed(browser()); !slices.Equal(got, merged) {
		t.Errorf("after a local change the browser socket lists %q, want %q", got, merged)
	}

	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships", nil))
	var read struct{ Ships []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil || !slices.Equal(listed(read.Ships), local) {
		t.Errorf("GET /api/ships lists %q (%v), want %q", listed(read.Ships), err, local)
	}
	var names []string
	for _, sh := range f.s.List() {
		names = append(names, sh.Session)
	}
	slices.Sort(names)
	if want := []string{"dory", "saltpaw"}; !slices.Equal(names, want) {
		t.Errorf("List() holds %q, want %q", names, want)
	}
}

func TestASocketOnTheUnversionedPathListsLocalShipsOnly(t *testing.T) {
	t.Parallel()
	f, other, dial := mergeFixture(t)
	other.set("marlin")
	classic := dial.ships("/ws", "")
	local := []string{thisStation + "/saltpaw"}
	if got := listed(classic()); !slices.Equal(got, local) {
		t.Fatalf("on connect /ws lists %q, want %q", got, local)
	}
	f.moor(t, "Dory", "work", prSeven)
	f.s.mooredMu.Lock()
	f.s.mooredLoaded = false
	f.s.mooredMu.Unlock()
	f.s.broadcast()
	local = []string{thisStation + "/dory", thisStation + "/saltpaw"}
	if got := listed(classic()); !slices.Equal(got, local) {
		t.Errorf("after a change /ws lists %q, want %q", got, local)
	}
}

func TestTheMergedMessageDoesNotGrowAStationsShipByEscapingIt(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	const ship = `{"session":"marlin","title":"<>&"}`
	f.s.StationShips = func() []json.RawMessage { return []json.RawMessage{json.RawMessage(ship)} }
	srv := httptest.NewServer((&server.Server{Hub: f.s.Hub, Modules: []server.Module{f.s}}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("no ships message: %v", err)
		}
		if strings.Contains(string(data), `"type":"ships"`) {
			if !strings.Contains(string(data), ship) {
				t.Errorf("the socket got %s, want the ship as sent: %s", data, ship)
			}
			return
		}
	}
}

func TestTheMergedMessageSaysWhichStationsAreOffline(t *testing.T) {
	t.Parallel()
	const neverSeen = "11111111111111111111111111111111"
	f, other, dial := mergeFixture(t)
	other.set("marlin")
	var mu sync.Mutex
	offline := map[string]server.OfflineStation{
		otherStation: {Seen: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), Reason: "on a different API version · update Mac Studio"},
		neverSeen:    {},
	}
	f.s.StationOffline = func() map[string]server.OfflineStation {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(offline)
	}
	browser, station := dial.raw("/ws/v1", ""), dial.raw("/ws/v1", otherStation)

	got := browser()
	want := `{"` + neverSeen + `":{},"` + otherStation + `":{"seen":"2026-01-01T12:00:00Z","reason":"on a different API version · update Mac Studio"}}`
	var wantOffline, gotOffline any
	if err := json.Unmarshal([]byte(want), &wantOffline); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(got["offline"], &gotOffline)
	if !reflect.DeepEqual(gotOffline, wantOffline) {
		t.Errorf("offline = %s, want %s", got["offline"], want)
	}
	if !strings.Contains(string(got["ships"]), `"marlin"`) {
		t.Errorf("ships = %s, want the offline station's ship still listed", got["ships"])
	}
	if own := station(); own["offline"] != nil {
		t.Errorf("a station socket was told offline = %s", own["offline"])
	}

	mu.Lock()
	offline = nil
	mu.Unlock()
	f.s.StationShipsChanged()
	if after := string(browser()["offline"]); after != "" && after != "{}" {
		t.Errorf("offline = %s once every station is online, want it absent or empty", after)
	}
}

// The own-ID write is the local route's, so its oversize answer differs from a forwarded one.
func TestAnOversizePositionForThisStationsOwnIDIsABadRequest(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	h := (&server.Server{Hub: f.s.Hub, Modules: []server.Module{&relay.Relay{Self: thisStation, Local: f.mux}}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/stations/"+thisStation+"/ships/saltpaw/position",
		strings.NewReader(`{"x":0.1,"y":0.1,"pad":"`+strings.Repeat("p", 4096)+`"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("answered %d %.100s, want 400", rec.Code, rec.Body)
	}
}
