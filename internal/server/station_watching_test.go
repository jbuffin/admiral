package server_test

// What a station's socket is told of the windows watched here.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/server"
)

func TestAStationIsToldHowMuchLongerTheWindowsHereCountAsWatched(t *testing.T) {
	const stationA, stationB = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	clock := &fakeClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	hub := server.NewHub()
	hub.Now = clock.Now
	gone := make(chan string, 4) // a station whose socket the server has finished with
	h := (&server.Server{Hub: hub, StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}).Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		if id := r.Header.Get("X-Test-Station"); id != "" {
			gone <- id
		}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func(station string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", &websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {station}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		return c
	}
	read := func(c *websocket.Conn) (m struct {
		Type  string `json:"type"`
		ForMS int    `json:"for_ms"`
	}) {
		t.Helper()
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for a message: %v", err)
		}
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	told := func(c *websocket.Conn, want int, when string) {
		t.Helper()
		m := read(c)
		for m.Type == "hello" {
			m = read(c)
		}
		if m.Type != "watching" || m.ForMS != want {
			t.Fatalf("%s: the station was sent %s for_ms %d, want watching for_ms %d", when, m.Type, m.ForMS, want)
		}
	}
	say := func(c *websocket.Conn, visible bool, idleMS int) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"type": "presence", "visible": visible, "idle_ms": idleMS})
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}

	a := dial(stationA)
	told(a, 0, "on connect with no window")
	window := dial("")
	say(window, true, 30000)
	told(a, 90000, "a window last used 30 s ago")
	clock.advance(10 * time.Second)
	say(window, true, 0)
	told(a, 120000, "the window used again")
	// A window in steady use gives the same length from a later moment, which has to be said again.
	clock.advance(10 * time.Second)
	say(window, true, 0)
	told(a, 120000, "used again later")

	b := dial(stationB)
	told(b, 120000, "on connect while a window is watched")
	ids := hub.Stations()
	slices.Sort(ids)
	if want := []string{stationA, stationB}; !slices.Equal(ids, want) {
		t.Errorf("connected stations %v, want %v", ids, want)
	}
	_ = b.CloseNow()
	select {
	case <-gone:
	case <-ctx.Done():
		t.Fatal("the server never finished with the closed station")
	}
	if got := hub.Stations(); !slices.Equal(got, []string{stationA}) {
		t.Errorf("connected stations %v after one left, want %v", got, stationA)
	}

	say(window, false, 0)
	told(a, 0, "the window hidden")
	say(window, true, 0)
	told(a, 120000, "the window shown again")
	_ = window.CloseNow()
	told(a, 0, "the window closed")

	other := dial("")
	say(other, true, 0)
	told(a, 120000, "another window")
	hub.Broadcast(map[string]string{"type": "marker"})
	for {
		m := read(other)
		if m.Type == "marker" {
			return
		}
		if m.Type == "watching" {
			t.Fatal("a window was sent watching, which is only for stations")
		}
	}
}
