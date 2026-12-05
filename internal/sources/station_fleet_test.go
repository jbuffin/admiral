package sources

// A station's socket is sent the order sources of the fleets it opened, and no others.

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

const stationSourcesConfig = `{"version":1,
  "fleets":{"work":{"name":"Work","claude":{}},"home":{"name":"Home","claude":{}}},
  "sources":{"w1":{"plugin":"notinstalled","fleet":"work"},"w2":{"plugin":"notinstalled","fleet":"work"},
    "h1":{"plugin":"notinstalled","fleet":"home"}}}`

func TestAStationIsSentOnlyTheSourcesOfItsOpenedFleets(t *testing.T) {
	f := newServiceFixture(t, stationSourcesConfig)
	hub := server.NewHub()
	f.Svc.Hub = hub
	f.Svc.Sup.OnChange = f.Svc.Notify
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(f.Svc.Sup.Wait)
	t.Cleanup(cancel)
	f.Svc.Sup.Start(ctx)
	srv := &server.Server{Hub: hub, Config: f.cfg, Modules: []server.Module{f.Svc},
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}
	srv.Messages = map[string]server.MessageHandler{"fleet_open": srv.FleetOpen, "fleet_close": srv.FleetClose}
	web := httptest.NewServer(srv.Handler())
	t.Cleanup(web.Close)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http")+"/ws/v1",
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {"0123456789abcdef0123456789abcdef"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	say := func(typ, fleet string) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"type": typ, "fleet": fleet})
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	// wantListed reads sources messages until one lists exactly want; none may list a source of a fleet not in may.
	wantListed := func(may []string, want ...string) {
		t.Helper()
		var got []string
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				t.Fatalf("the station was last sent the sources %q, want %q: %v", got, want, err)
			}
			var m struct {
				Type    string       `json:"type"`
				Sources []SourceView `json:"sources"`
			}
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if m.Type != "sources" {
				continue
			}
			got = nil
			for _, v := range m.Sources {
				got = append(got, v.Key)
				if !slices.Contains(may, v.Fleet) {
					t.Fatalf("the station was sent source %s of fleet %s with only %q open", v.Key, v.Fleet, may)
				}
			}
			slices.Sort(got)
			if slices.Equal(got, want) {
				return
			}
		}
	}

	say("fleet_open", "work")
	wantListed([]string{"work"}, "w1", "w2")

	ran := make(chan struct{})
	go func() { defer close(ran); f.Svc.Run(ctx) }()
	t.Cleanup(func() { <-ran })
	t.Cleanup(cancel)
	if code, body := f.do(http.MethodDelete, "/w2", nil); code < 200 || code > 299 {
		t.Fatalf("removing w2 = %d %s", code, body)
	}
	wantListed([]string{"work"}, "w1")

	say("fleet_open", "home")
	wantListed([]string{"work", "home"}, "h1", "w1")
	say("fleet_close", "work")
	// The repeat open after it says the close was dealt with.
	say("fleet_open", "home")
	wantListed([]string{"home"}, "h1")
}
