package shipconv

// A paired station's socket is served a conversation as a window is.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jbuffin/admiral/internal/server"
)

func TestConversationSocket_AStationGetsTheAckAndTheAppends(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	appendTo(t, f.path("zz"), lines(1, 3))
	f.ship("s", f.path("zz"))
	srv := httptest.NewServer((&server.Server{Hub: server.NewHub(), Messages: f.svc.Messages(), Modules: []server.Module{f.svc},
		StationOf: func(*http.Request) string { return "0123456789abcdef0123456789abcdef" },
	}).Handler())
	t.Cleanup(srv.Close)
	station := dial(t, srv.URL)
	station.send("conversation_open", "s")
	station.opened("s")
	appendTo(t, f.path("zz"), line(4))
	if m := station.next("the append, on a station's socket"); m["ship"] != "s" || len(texts(m)) != 1 {
		t.Errorf("a station was pushed %v, want the one appended item of s", m)
	}
}
