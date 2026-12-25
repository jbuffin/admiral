package ships

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

type reported struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Ships   int    `json:"ships"`
}

func TestTheHostsStateVersionAndShipsAreReportedAndPushed(t *testing.T) {
	p := newPipeShips(t)
	report := &HostReport{Ships: p.s, Hub: p.s.Hub}
	done := make(chan struct{})
	ctx, stop := context.WithCancel(t.Context())
	go func() { defer close(done); report.Run(ctx) }()
	t.Cleanup(func() { stop(); <-done })
	mux := http.NewServeMux()
	report.Routes(mux)
	srv := httptest.NewServer((&server.Server{Hub: p.s.Hub, Modules: []server.Module{report}}).Handler())
	t.Cleanup(srv.Close)
	read, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(read, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	pushed := func(want reported) {
		t.Helper()
		var last reported
		for {
			_, data, err := conn.Read(read)
			if err != nil {
				t.Fatalf("never pushed %+v; last %+v: %v", want, last, err)
			}
			var m struct {
				Type string   `json:"type"`
				Host reported `json:"host"`
			}
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if m.Type != "session_host" {
				continue
			}
			if last = m.Host; last == want {
				return
			}
		}
	}

	pushed(reported{State: sessionhost.HostDown})

	p.start(t, "alpha")
	p.record(t, "alpha", firstConversation, time.Time{})
	p.record(t, "lost", secondConversation, time.Now())
	ended := moor.LaunchRecord{Record: moor.Record{Name: "ended", Session: "ended", Fleet: "work"}, Ended: true}
	if err := moor.WriteLaunch(p.s.Launcher.Home, ended); err != nil {
		t.Fatal(err)
	}
	report.Broadcast()
	pushed(reported{State: sessionhost.HostOK, Version: "test", Ships: 1})

	p.exit(t)
	p.pipe.Outdate("0.9.0")
	if err := sessionhost.Outdated(t.Context(), p.host); err == nil {
		t.Fatal("the host is not taken for outdated")
	}
	outdated := reported{State: sessionhost.HostOutdated, Version: "0.9.0", Ships: 1}
	pushed(outdated)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/session-host", nil))
	var got struct {
		Host reported `json:"host"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Host != outdated {
		t.Errorf("GET /api/session-host = %s (%v), want %+v", rec.Body, err, outdated)
	}
}
