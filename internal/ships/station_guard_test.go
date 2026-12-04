package ships

// A paired station's request passes the merge guard on the routes that act on a ship, since that station already guarded its own engineer.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stationGuardedMux is a Service whose merge guard wants the merge token and whose station callers carry X-Test-Station.
func stationGuardedMux(t *testing.T) *http.ServeMux {
	t.Helper()
	f := mooredService(t, map[string]*pollGitHub{"work": {}})
	f.s.StationOf = func(r *http.Request) string { return r.Header.Get("X-Test-Station") }
	return guardedMux(f.s)
}

func serveAs(mux *http.ServeMux, station, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if station != "" {
		req.Header.Set("X-Test-Station", station)
	}
	if token != "" {
		req.Header.Set("X-Admiral-Merge-Token", token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestAPairedStationNeedsNoMergeTokenToActOnAShip(t *testing.T) {
	for name, r := range map[string]struct{ method, path, body string }{
		"merge":            {"POST", "/api/ships/Nobody/merge", `{}`},
		"auto-merge":       {"PUT", "/api/ships/Nobody/auto-merge", `{"auto_merge":true}`},
		"update branch":    {"POST", "/api/ships/Nobody/update-branch", `{}`},
		"ready for review": {"POST", "/api/ships/Nobody/ready-for-review", `{}`},
		"link a stack":     {"POST", "/api/ships/Nobody/stack", `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			mux := stationGuardedMux(t)
			// The engineer's own request with the token is the answer a station should get too.
			want := serveAs(mux, "", r.method, r.path, r.body, "fake-token-merge")
			got := serveAs(mux, "station-b", r.method, r.path, r.body, "")
			if got.Code != want.Code || got.Body.String() != want.Body.String() || got.Code == http.StatusForbidden {
				t.Errorf("a station got %d %s, want the route's own %d %s", got.Code, got.Body, want.Code, want.Body)
			}
			if other := serveAs(mux, "", r.method, r.path, r.body, ""); other.Code != http.StatusForbidden {
				t.Errorf("a caller that is no station and has no token got %d %s, want 403", other.Code, other.Body)
			}
		})
	}
}

func TestAPairedStationCannotLaunchWithAutoMergeWithoutTheMergeToken(t *testing.T) {
	mux := stationGuardedMux(t)
	rec := serveAs(mux, "station-b", "POST", "/api/ships", `{"fleet":"work","auto_merge":true,"autopilot":true}`, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("answered %d %s, want 403", rec.Code, rec.Body)
	}
}
