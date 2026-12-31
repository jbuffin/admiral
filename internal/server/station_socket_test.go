package server_test

// What a station's socket is sent, and what the server takes from it.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
)

// shipsAndMore sends on connect as the ships, inbox and attention services do, and as another module does.
type shipsAndMore struct{ connected chan string }

func (shipsAndMore) Routes(*http.ServeMux) {}

func (m shipsAndMore) Connected(c *server.Client) {
	id, is := c.Station()
	m.connected <- fmt.Sprintf("%s %v", id, is)
	_ = c.Send(map[string]string{"type": "attention"})
	_ = c.SendOnce("config", func() any { return map[string]string{"type": "config", "at": "connect"} })
	_ = c.SendOnce("inbox", func() any { return map[string]string{"type": "inbox"} })
	_ = c.SendOnce("attention", func() any { return map[string]string{"type": "attention"} })
	_ = c.SendOnce("ships", func() any { return map[string]string{"type": "ships"} })
}

func TestAStationSocketIsSentOnlyShipsInboxAndAttentionAndNothingItSaysCounts(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfg.Close)
	hub := server.NewHub()
	heard := make(chan string, 16)
	messages := map[string]server.MessageHandler{}
	inbound := []string{"push_follow", "push_unfollow", "marker", "conversation_open", "conversation_close"}
	for _, kind := range inbound {
		messages[kind] = func(_ context.Context, c *server.Client, _ json.RawMessage) {
			heard <- kind
			if kind == "conversation_open" {
				_ = c.SendConversation(map[string]string{"type": "attention"})
				_ = c.SendConversation(map[string]string{"Type": "conversation"})
				_ = c.SendConversation(map[string]string{"type": "conversation_opened"})
				_ = c.SendConversation(map[string]string{"type": "conversation"})
			}
		}
	}
	connected := make(chan string, 2)
	srv := httptest.NewServer((&server.Server{Hub: hub, Config: cfg, Messages: messages, Modules: []server.Module{shipsAndMore{connected}},
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
	}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func(stationID string) *websocket.Conn {
		t.Helper()
		h := http.Header{"X-Test-Station": {stationID}}
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", &websocket.DialOptions{HTTPHeader: h})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		return c
	}
	// until reads message types up to and including last, leaving out the greeting every socket gets.
	until := func(c *websocket.Conn, last string) []string {
		t.Helper()
		var got []string
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				t.Fatalf("after %v, waiting for %s: %v", got, last, err)
			}
			var m struct{ Type string }
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if m.Type != "hello" {
				got = append(got, m.Type)
			}
			if m.Type == last {
				return got
			}
		}
	}
	say := func(c *websocket.Conn, v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}

	station := dial("0123456789abcdef0123456789abcdef")
	if got, want := until(station, "ships"), []string{"watching", "inbox", "attention", "ships"}; !slices.Equal(got, want) {
		t.Errorf("on connect a station was sent %v, want %v", got, want)
	}
	window := dial("")
	until(window, "ships")
	if got, want := []string{<-connected, <-connected}, []string{"0123456789abcdef0123456789abcdef true", " false"}; !slices.Equal(got, want) {
		t.Errorf("modules were told of %q, want %q", got, want)
	}
	if n := hub.Windows(); n != 1 {
		t.Errorf("%d windows with a window and a station connected, want 1", n)
	}

	hub.Broadcast(map[string]string{"type": "attention"})
	hub.BroadcastOnce("inbox", func() any { return map[string]string{"type": "inbox", "changed": "yes"} })
	hub.BroadcastOnce("config", func() any { return map[string]string{"type": "config"} })
	hub.SendPaths([]string{""}, map[string]string{"type": "move"}, time.Second)
	hub.BroadcastOnceWindows("count", func(*server.Client) any { return map[string]string{"type": "count"} })
	hub.BroadcastOnceWindows("attention", func(*server.Client) any { return map[string]string{"type": "attention", "changed": "yes"} })
	hub.BroadcastOnce("ships", func() any { return map[string]string{"type": "ships", "changed": "yes"} })
	if got, want := until(station, "ships"), []string{"inbox", "attention", "ships"}; !slices.Equal(got, want) {
		t.Errorf("after broadcasts a station was sent %v, want %v", got, want)
	}
	if got, want := until(window, "ships"), []string{"attention", "inbox", "config", "move", "count", "attention", "ships"}; !slices.Equal(got, want) {
		t.Errorf("a window was sent %v, want %v", got, want)
	}

	say(station, map[string]any{"type": "presence", "visible": true, "idle_ms": 0})
	for _, kind := range inbound {
		say(station, map[string]string{"type": kind})
	}
	// The server reads in order, so the close being heard says all before it were handled.
	var got []string
	for len(got) == 0 || got[len(got)-1] != "conversation_close" {
		select {
		case kind := <-heard:
			got = append(got, kind)
		case <-ctx.Done():
			t.Fatalf("a station's messages reached %v, want its conversation_open and conversation_close", got)
		}
	}
	if want := []string{"conversation_open", "conversation_close"}; !slices.Equal(got, want) {
		t.Errorf("a station's messages reached %v, want only %v", got, want)
	}
	if hub.Watching() {
		t.Error("a station's presence counts as watching")
	}
	hub.BroadcastOnce("ships", func() any { return map[string]string{"type": "ships", "changed": "again"} })
	if got, want := until(station, "ships"), []string{"conversation_opened", "conversation", "ships"}; !slices.Equal(got, want) {
		t.Errorf("a station that opened a conversation was sent %v, want %v", got, want)
	}
}
