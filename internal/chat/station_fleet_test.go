package chat

// A fleet a station holds open is served its chat and counts as watched.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
)

type stationChat struct {
	t   *testing.T
	ctx context.Context
	c   *websocket.Conn
}

// newStationChat connects one station to s and no window.
func newStationChat(t *testing.T, s *Service, raw string) *stationChat {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfg.Close)
	s.Hub = server.NewHub()
	srv := &server.Server{Hub: s.Hub, Config: cfg, Modules: []server.Module{s},
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}
	srv.Messages = map[string]server.MessageHandler{"fleet_open": srv.FleetOpen, "fleet_close": srv.FleetClose}
	web := httptest.NewServer(srv.Handler())
	t.Cleanup(web.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http")+"/ws/v1",
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {"0123456789abcdef0123456789abcdef"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	// The server writes its hello before the hub has the client, so wait on the hub.
	for s.Hub.Len() < 1 {
		if ctx.Err() != nil {
			t.Fatal("the hub never had the station")
		}
		time.Sleep(time.Millisecond)
	}
	return &stationChat{t: t, ctx: ctx, c: c}
}

// open opens fleet and returns the chats sent before its fleet_opened.
func (st *stationChat) open(fleet string) []wire {
	st.t.Helper()
	b, _ := json.Marshal(map[string]string{"type": "fleet_open", "fleet": fleet})
	if err := st.c.Write(st.ctx, websocket.MessageText, b); err != nil {
		st.t.Fatal(err)
	}
	var chats []wire
	for {
		switch m := st.next(); m.Type {
		case "chat":
			chats = append(chats, m)
		case "fleet_opened":
			return chats
		}
	}
}

func (st *stationChat) next() wire {
	st.t.Helper()
	_, data, err := st.c.Read(st.ctx)
	if err != nil {
		st.t.Fatalf("reading the station's socket: %v", err)
	}
	var m wire
	if err := json.Unmarshal(data, &m); err != nil {
		st.t.Fatal(err)
	}
	return m
}

const stationFleets = `{"version":1,"fleets":{"a":{"name":"A","claude":{}},"b":{"name":"B","claude":{}}}}`

func TestAStationsOpenOfAFleetSendsItsChat(t *testing.T) {
	t.Parallel()
	s := harnessService(t, stationFleets, fakeProbes{})
	st := newStationChat(t, s, stationFleets)
	chats := st.open("a")
	if len(chats) != 1 || chats[0].Fleet != "a" || chats[0].Running {
		t.Errorf("opening a sent the chats %+v, want a's alone, not running", chats)
	}
}

func TestAStationsOpenOfAFleetWithItsChatOffSendsNoChat(t *testing.T) {
	t.Parallel()
	s := harnessService(t, stationFleets, fakeProbes{"b/claude/bot.mcp_fence": {"failed", "a tool answered"}})
	st := newStationChat(t, s, stationFleets)
	if chats := st.open("b"); len(chats) != 0 {
		t.Errorf("opening b, whose chat is off, sent %+v", chats)
	}
}

func TestAFleetAStationHoldsIsWatchedWithNoWindow(t *testing.T) {
	t.Parallel()
	s := harnessService(t, stationFleets, fakeProbes{})
	var reads int
	s.OnQuestions = func() { reads++ }
	st := newStationChat(t, s, stationFleets)
	st.open("a")
	// Each fleet's next watched read then has both a chat change to push and questions that moved.
	for _, key := range []string{"a", "b"} {
		fc := s.chat(key)
		fc.mu.Lock()
		fc.startErr = "fake start refusal of " + key
		fc.mu.Unlock()
		fc.cmu.Lock()
		fc.qSig = "stale"
		fc.cmu.Unlock()
	}
	s.watch()
	if reads != 1 {
		t.Fatalf("the chats' questions moved %d times, want once, for the fleet the station holds", reads)
	}
	if m := st.next(); m.Type != "chat" || m.Fleet != "a" || m.Error != "fake start refusal of a" {
		t.Errorf("the station was pushed %+v, want a's changed chat", m)
	}
}
