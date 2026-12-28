// The session host report of a tmux station with servers that have stopped answering.
package ships

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// stalledHost is a host that says which of its tmux servers have stopped answering.
type stalledHost struct {
	sessionhost.SessionHost
	stalled []sessionhost.Unanswered
}

func (h stalledHost) Status() (sessionhost.HostStatus, <-chan struct{}) {
	return sessionhost.HostStatus{State: sessionhost.HostNotAnswering}, nil
}

func (h stalledHost) NotAnswering() []sessionhost.Unanswered { return h.stalled }

func TestTheReportNamesEachServerThatStoppedAnsweringWithItsShips(t *testing.T) {
	p := newPipeShips(t)
	dir := p.s.Launcher.Home
	fleet, station, healthy := filepath.Join(dir, "tmux", "work.sock"), filepath.Join(dir, "tmux.sock"), filepath.Join(dir, "tmux", "play.sock")
	for name, r := range map[string]struct {
		socket string
		lost   time.Time
	}{
		"one":    {socket: fleet},
		"two":    {socket: fleet},
		"legacy": {socket: station},
		"fine":   {socket: healthy},
		"gone":   {socket: fleet, lost: time.Now()},
	} {
		if err := moor.WriteLaunch(dir, moor.LaunchRecord{Record: moor.Record{Name: name, Session: name, Fleet: "work"}, Socket: r.socket, LostAt: r.lost}); err != nil {
			t.Fatal(err)
		}
	}
	p.s.Host = stalledHost{SessionHost: p.host, stalled: []sessionhost.Unanswered{{Fleet: "work", Socket: fleet}, {Socket: station}}}
	mux := http.NewServeMux()
	(&HostReport{Ships: p.s, Hub: p.s.Hub,
		Guard:   func(h http.Handler) http.Handler { return h },
		Restart: func(context.Context) error { t.Error("the restart ran"); return nil },
	}).Routes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/session-host", nil))

	want := `{"type":"session_host","host":{"state":"not_answering","ships":4,"not_answering":[{"fleet":"work","ships":2},{"ships":1}]}}`
	var got, expected any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s: %v", rec.Body, err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("GET /api/session-host = %s, want %s", rec.Body, want)
	}
	if strings.Contains(rec.Body.String(), ".sock") {
		t.Errorf("the report names a socket: %s", rec.Body)
	}

	restart := httptest.NewRecorder()
	mux.ServeHTTP(restart, httptest.NewRequest("POST", "/api/session-host/restart", nil))
	if restart.Code != http.StatusConflict {
		t.Errorf("POST /api/session-host/restart = %d %s, want 409", restart.Code, restart.Body)
	}
}
