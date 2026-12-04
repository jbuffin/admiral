package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/server"
)

func TestAStationSocketAloneDoesNotCountAsWatchingAChat(t *testing.T) {
	s := harnessService(t, `{"version":1,"fleets":{"a":{"name":"A","claude":{}}}}`, fakeProbes{})
	s.Hub = server.NewHub()
	reads := 0
	s.OnQuestions = func() { reads++ }
	// The next read of the questions then reports them as moved.
	s.chat("a").qSig = "stale"
	srv := httptest.NewServer((&server.Server{Hub: s.Hub,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
	}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	want := 0
	connect := func(stationID string) {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws",
			&websocket.DialOptions{HTTPHeader: http.Header{"X-Test-Station": {stationID}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		// The server writes its hello before the hub has the client, so wait on the hub.
		want++
		for s.Hub.Len() < want {
			if ctx.Err() != nil {
				t.Fatalf("hub has %d clients, want %d", s.Hub.Len(), want)
			}
			time.Sleep(time.Millisecond)
		}
	}

	connect("0123456789abcdef0123456789abcdef")
	s.watch()
	if reads != 0 {
		t.Error("an idle chat was read with only a station connected")
	}
	connect("")
	s.watch()
	if reads != 1 {
		t.Errorf("with a window connected the chat was read %d times, want 1", reads)
	}
}
