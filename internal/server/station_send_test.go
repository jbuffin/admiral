package server_test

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

func TestSendStationsSkipsWindows(t *testing.T) {
	hub := server.NewHub()
	joined := make(chan struct{}, 1)
	h := (&server.Server{Hub: hub, StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
		Messages: map[string]server.MessageHandler{"joined": func(context.Context, *server.Client, json.RawMessage) { joined <- struct{}{} }}}).Handler()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func(station string) (*websocket.Conn, func(last string) []string) {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", &websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {station}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		return c, func(last string) []string {
			t.Helper()
			var seen []string
			for !slices.Contains(seen, last) {
				_, data, err := c.Read(ctx)
				if err != nil {
					t.Fatalf("waiting for %s after %v: %v", last, seen, err)
				}
				var m struct {
					Type string `json:"type"`
				}
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				seen = append(seen, m.Type)
			}
			return seen
		}
	}

	conn, window := dial("")
	// The window is in the hub once a message of its own has been handled.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"joined"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-joined:
	case <-ctx.Done():
		t.Fatal("the window never joined")
	}
	_, station := dial("0123456789abcdef0123456789abcdef")
	station("watching")

	hub.SendStations(map[string]string{"type": "push"})
	hub.Broadcast(map[string]string{"type": "marker"})

	station("push")
	if got := window("marker"); slices.Contains(got, "push") {
		t.Errorf("a window was sent %v", got)
	}
}
