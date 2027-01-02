package inbox_test

// Whose items each kind of caller is sent when stations are paired.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	selfStation  = "00000000000000000000000000000000"
	otherStation = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// testCtx ends shortly before the test binary's own deadline, so a hang fails and cleans up.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		return context.Background()
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(-5*time.Second))
	t.Cleanup(cancel)
	return ctx
}

type stationInbox struct {
	t    *testing.T
	s    *inbox.Service
	home string
	url  string

	mu   sync.Mutex
	held []json.RawMessage
}

func newStationInbox(t *testing.T) *stationInbox {
	t.Helper()
	v := &stationInbox{t: t, home: t.TempDir()}
	hub := server.NewHub()
	v.s = &inbox.Service{Home: v.home, Hub: hub, Self: selfStation, StationItems: func() []json.RawMessage {
		v.mu.Lock()
		defer v.mu.Unlock()
		return slices.Clone(v.held)
	}}
	srv := httptest.NewServer((&server.Server{Hub: hub, Modules: []server.Module{v.s},
		Bearer:    func(r *http.Request) bool { return r.Header.Get("Authorization") != "" },
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
	}).Handler())
	t.Cleanup(srv.Close)
	v.url = srv.URL
	return v
}

func (v *stationInbox) hold(ids ...string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.held = nil
	for _, id := range ids {
		v.held = append(v.held, json.RawMessage(`{"id":"`+id+`","station":"`+otherStation+`"}`))
	}
}

// local writes an item whose file names a station, as a ship can.
func (v *stationInbox) local(id string, pad int) {
	v.t.Helper()
	it := question(id, "2026-10-22T10:00:00Z")
	it["station"] = otherStation
	it["pad"] = strings.Repeat("x", pad)
	writeItem(v.t, shipDir(v.t, v.home, "s1"), id+".json", it)
	v.s.Refresh()
}

func (v *stationInbox) dial(path string, h http.Header) *websocket.Conn {
	v.t.Helper()
	c, _, err := websocket.Dial(testCtx(v.t), "ws"+strings.TrimPrefix(v.url, "http")+path, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		v.t.Fatal(err)
	}
	c.SetReadLimit(-1)
	v.t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

// nextInbox is the next inbox message's size and its items as "station/id"; "-" is an item with no station field.
func nextInbox(t *testing.T, c *websocket.Conn) (int, []string) {
	t.Helper()
	ctx := testCtx(t)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("no inbox message: %v", err)
		}
		var m struct {
			Type  string
			Items []map[string]any
		}
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if m.Type == "inbox" {
			return len(data), stationIDs(m.Items)
		}
	}
}

func stationIDs(items []map[string]any) []string {
	out := []string{}
	for _, it := range items {
		station := "-"
		if s, ok := it["station"]; ok {
			station, _ = s.(string)
		}
		id, _ := it["id"].(string)
		out = append(out, station+"/"+id)
	}
	// The order of a merged list is not part of the behavior.
	slices.Sort(out)
	return out
}

func TestWindowsAndDevicesAreListedEveryStationsItems(t *testing.T) {
	v := newStationInbox(t)
	v.local("mine", 0)
	v.hold("theirs")
	want := []string{selfStation + "/mine", otherStation + "/theirs"}
	window := v.dial("/ws/v1", nil)
	if _, got := nextInbox(t, window); !slices.Equal(got, want) {
		t.Errorf("a window was sent %q, want %q", got, want)
	}
	if _, got := nextInbox(t, v.dial("/ws/v1", http.Header{"Authorization": {"Bearer fake-token-1"}})); !slices.Equal(got, want) {
		t.Errorf("a bearer device was sent %q, want %q", got, want)
	}
	v.hold("theirs", "later")
	v.s.StationItemsChanged()
	if _, got := nextInbox(t, window); !slices.Equal(got, []string{selfStation + "/mine", otherStation + "/later", otherStation + "/theirs"}) {
		t.Errorf("after a station's items changed a window was sent %q", got)
	}
}

func TestStationsTheClassicUIAndTheRouteGetLocalItemsNamingNoStation(t *testing.T) {
	v := newStationInbox(t)
	v.local("mine", 0)
	v.hold("theirs")
	want := []string{"-/mine"}
	if _, got := nextInbox(t, v.dial("/ws", nil)); !slices.Equal(got, want) {
		t.Errorf("the classic socket was sent %q, want %q", got, want)
	}
	mux := http.NewServeMux()
	v.s.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/inbox", nil))
	var body struct{ Items []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if got := stationIDs(body.Items); !slices.Equal(got, want) {
		t.Errorf("GET /api/inbox listed %q, want %q", got, want)
	}
	if _, got := nextInbox(t, v.dial("/ws/v1", http.Header{"X-Test-Station": {otherStation}})); !slices.Equal(got, want) {
		t.Errorf("a station was sent %q, want %q", got, want)
	}
}

func TestAStationIsSentAdmiralsOwnItemsToo(t *testing.T) {
	v := newStationInbox(t)
	v.local("mine", 0)
	writeItem(t, shipDir(t, v.home, inbox.AdmiralSession), "ours.json", question("ours", "2026-10-22T10:00:00Z"))
	v.s.Refresh()
	if _, got := nextInbox(t, v.dial("/ws/v1", nil)); len(got) != 2 {
		t.Fatalf("a window was sent %q, want both items", got)
	}
	if _, got := nextInbox(t, v.dial("/ws/v1", http.Header{"X-Test-Station": {otherStation}})); !slices.Equal(got, []string{"-/mine", "-/ours"}) {
		t.Errorf("a station was sent %q, want the ship's item and Admiral's own", got)
	}
}

func TestAStationIsSentOnlyTheItemsThatFitItsByteBudget(t *testing.T) {
	v := newStationInbox(t)
	const size = 900 << 10 // under the cap on one item
	ids := []string{}
	for i := range inbox.MaxStationBytes/size + 2 {
		id := "q" + string(rune('a'+i))
		v.local(id, size)
		ids = append(ids, id)
	}
	n, got := nextInbox(t, v.dial("/ws/v1", http.Header{"X-Test-Station": {otherStation}}))
	if n > inbox.MaxStationBytes {
		t.Errorf("a station was sent %d bytes, want at most %d", n, inbox.MaxStationBytes)
	}
	if len(got) == 0 || len(got) >= len(ids) {
		t.Errorf("a station was sent %d of %d items, want those that fit", len(got), len(ids))
	}
	if _, all := nextInbox(t, v.dial("/ws/v1", nil)); len(all) != len(ids) {
		t.Errorf("a window was sent %d of %d items", len(all), len(ids))
	}
}
