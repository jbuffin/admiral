package server_test

// What a station's socket is sent for the fleets it opens, and for no others.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
)

// fleetModule snapshots an opened fleet's chat and the sources, always with the same bytes.
type fleetModule struct{ opened atomic.Int32 }

func (*fleetModule) Routes(*http.ServeMux)    {}
func (*fleetModule) Connected(*server.Client) {}

func (m *fleetModule) FleetOpened(c *server.Client, fleet string) {
	m.opened.Add(1)
	_ = c.SendOnce("chat:"+fleet, func() any { return map[string]string{"type": "chat", "fleet": fleet} })
	_ = c.SendOnce("sources", func() any { return map[string]string{"type": "sources"} })
}

type fleetRig struct {
	t      *testing.T
	ctx    context.Context
	url    string
	hub    *server.Hub
	module *fleetModule
	marks  int
}

// newFleetRig has fleets w, x and f01 to f17.
func newFleetRig(t *testing.T) *fleetRig {
	t.Helper()
	fleets := []string{`"w":{"name":"W","claude":{}}`, `"x":{"name":"X","claude":{}}`}
	for i := 1; i <= 17; i++ {
		fleets = append(fleets, fmt.Sprintf(`"f%02d":{"name":"F%02d","claude":{}}`, i, i))
	}
	home := t.TempDir()
	raw := `{"version":1,"fleets":{` + strings.Join(fleets, ",") + `}}`
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfg.Close)
	if e := cfg.View().Error; e != nil {
		t.Fatalf("the rig's config does not load: %s", e.Message)
	}
	r := &fleetRig{t: t, hub: server.NewHub(), module: &fleetModule{}}
	s := &server.Server{Hub: r.hub, Config: cfg, Modules: []server.Module{r.module},
		StationOf: func(req *http.Request) string { return req.Header.Get("X-Test-Station") }}
	s.Messages = map[string]server.MessageHandler{"fleet_open": s.FleetOpen, "fleet_close": s.FleetClose,
		"conversation_open": func(_ context.Context, c *server.Client, _ json.RawMessage) {
			_ = c.SendConversation(map[string]string{"type": "conversation_opened"})
		}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	r.url = "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/v1"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	r.ctx = ctx
	return r
}

func (r *fleetRig) dial(stationID string) *websocket.Conn {
	r.t.Helper()
	want := r.hub.Len() + 1
	c, _, err := websocket.Dial(r.ctx, r.url, &websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {stationID}}})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = c.CloseNow() })
	// A browser's config of 19 fleets is past the client library's 32 KiB.
	c.SetReadLimit(-1)
	// The server writes its hello before the hub has the client, so wait on the hub.
	for r.hub.Len() < want {
		if r.ctx.Err() != nil {
			r.t.Fatalf("hub has %d clients, want %d", r.hub.Len(), want)
		}
		time.Sleep(time.Millisecond)
	}
	return c
}

func (r *fleetRig) station() *websocket.Conn { return r.dial("0123456789abcdef0123456789abcdef") }

// until reads "type fleet" up to and including last, leaving out the greeting.
func (r *fleetRig) until(c *websocket.Conn, last string) []string {
	r.t.Helper()
	var got []string
	for {
		_, data, err := c.Read(r.ctx)
		if err != nil {
			r.t.Fatalf("after %q, waiting for %q: %v", got, last, err)
		}
		var m struct{ Type, Fleet, Mark string }
		if err := json.Unmarshal(data, &m); err != nil {
			r.t.Fatal(err)
		}
		seen := strings.TrimSpace(m.Type + " " + m.Fleet + m.Mark)
		if m.Type != "hello" && m.Type != "config" && m.Type != "watching" {
			got = append(got, seen)
		}
		if seen == last {
			return got
		}
	}
}

func (r *fleetRig) say(c *websocket.Conn, raw string) {
	r.t.Helper()
	if err := c.Write(r.ctx, websocket.MessageText, []byte(raw)); err != nil {
		r.t.Fatal(err)
	}
}

// open opens fleet and returns what came before its fleet_opened, sorted.
func (r *fleetRig) open(c *websocket.Conn, fleet string) []string {
	r.t.Helper()
	r.say(c, fmt.Sprintf(`{"type":"fleet_open","fleet":%q}`, fleet))
	got := r.until(c, "fleet_opened "+fleet)
	got = got[:len(got)-1]
	slices.Sort(got)
	return got
}

func (r *fleetRig) close(c *websocket.Conn, fleet string) {
	r.t.Helper()
	r.say(c, fmt.Sprintf(`{"type":"fleet_close","fleet":%q}`, fleet))
}

// barrier returns once the server has dealt with all c said before it.
func (r *fleetRig) barrier(c *websocket.Conn) {
	r.t.Helper()
	r.say(c, `{"type":"conversation_open"}`)
	r.until(c, "conversation_opened")
}

// pushed broadcasts a change of each fleet's chat and of the sources, and returns what c got of them.
func (r *fleetRig) pushed(c *websocket.Conn, fleets ...string) []string {
	r.t.Helper()
	r.marks++
	mark := fmt.Sprint("-", r.marks)
	for _, f := range fleets {
		r.hub.BroadcastOnce("chat:"+f, func() any { return map[string]string{"type": "chat", "fleet": f, "mark": mark} })
	}
	r.hub.BroadcastOnce("sources", func() any { return map[string]string{"type": "sources", "mark": mark} })
	// Every station is sent ships, so it arriving says nothing more is on its way.
	r.hub.BroadcastOnce("ships", func() any { return map[string]string{"type": "ships", "mark": mark} })
	got := r.until(c, "ships "+mark)
	for i := range got {
		got[i] = strings.TrimSuffix(got[i], mark)
		got[i] = strings.TrimSpace(got[i])
	}
	return got[:len(got)-1]
}

func wantMessages(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s the socket got %q, want %q", what, got, want)
	}
}

func TestAStationGetsAFleetsChatAndSourcesOnlyWhileItHasItOpen(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	c := r.station()
	wantMessages(t, "before any open", r.pushed(c, "w", "x"))
	wantMessages(t, "on opening w", r.open(c, "w"), "chat w", "sources")
	wantMessages(t, "with w open", r.pushed(c, "w", "x"), "chat w", "sources")
	r.close(c, "w")
	// The open after it being answered says the close was dealt with.
	r.open(c, "x")
	wantMessages(t, "with w closed and x open", r.pushed(c, "w", "x"), "chat x", "sources")
	r.close(c, "x")
	r.barrier(c)
	wantMessages(t, "with every fleet closed", r.pushed(c, "w", "x"))
}

func TestAStationsRepeatedOpenSendsTheSnapshotAgain(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	c := r.station()
	wantMessages(t, "on opening w", r.open(c, "w"), "chat w", "sources")
	wantMessages(t, "on opening w again", r.open(c, "w"), "chat w", "sources")
	r.close(c, "w")
	wantMessages(t, "on opening w after closing it", r.open(c, "w"), "chat w", "sources")
}

func TestAStationsOpenOfNoFleetOfThisStationGetsNoReply(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	c := r.station()
	for _, raw := range []string{
		`{"type":"fleet_open","fleet":"ghost"}`,
		`{"type":"fleet_open","fleet":"../w"}`,
		`{"type":"fleet_open","fleet":""}`,
		`{"type":"fleet_open","fleet":7}`,
		`{"type":"fleet_open"}`,
	} {
		r.say(c, raw)
	}
	// Messages are served in order, so w's snapshot arriving first says none of those was answered.
	wantMessages(t, "after five bad opens, on opening w", r.open(c, "w"), "chat w", "sources")
	if n := r.module.opened.Load(); n != 1 {
		t.Errorf("modules were told of %d opens, want 1", n)
	}
}

func TestABrowsersFleetOpenChangesNothing(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	browser, station := r.dial(""), r.station()
	r.say(browser, `{"type":"fleet_open","fleet":"w"}`)
	r.say(browser, `{"type":"fleet_close","fleet":"w"}`)
	r.open(station, "w")
	wantMessages(t, "after its own fleet_open and fleet_close", r.pushed(browser, "w", "x"), "chat w", "chat x", "sources")
	if n := r.module.opened.Load(); n != 1 {
		t.Errorf("modules were told of %d opens, want only the station's", n)
	}
}

func TestAStationsSeventeenthFleetClosesTheOldest(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	c := r.station()
	for i := 1; i <= 17; i++ {
		r.open(c, fmt.Sprintf("f%02d", i))
	}
	wantMessages(t, "after 17 opens", r.pushed(c, "f01", "f02", "f17"), "chat f02", "chat f17", "sources")
}
