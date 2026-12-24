package relay_test

// The opened station reads and starts another station's update through four fixed routes.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testnet"
)

var (
	updateReads = []route{
		{http.MethodGet, "update"},
		{http.MethodGet, "update/upgrade"},
	}
	updateStarts = []route{
		{http.MethodPost, "update/upgrade"},
		{http.MethodPost, "update/restart"},
	}
)

func updateRoutes() []route { return append(append([]route{}, updateReads...), updateStarts...) }

// pageToken is what the page sends: its merge token on a write and nothing on a read.
func pageToken(r route) string {
	if r.method == http.MethodPost {
		return mergeToken
	}
	return ""
}

func TestAnUpdateRouteReachesTheStationWithNoBodyOrQueryOfTheCallers(t *testing.T) {
	t.Parallel()
	for _, r := range updateRoutes() {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusAccepted, `{"from":"owner"}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest) + "?version=9.9.9",
				body: `{"version":"9.9.9","url":"https://example.invalid/a.tgz"}`, token: pageToken(r)})
			forwarded(t, p, got, r, "", "")
		})
	}
}

func TestAnUpdateRouteForThisStationsOwnIDIsAnsweredHere(t *testing.T) {
	t.Parallel()
	for _, r := range updateRoutes() {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(selfID, r.rest), token: pageToken(r)})
			want := request{method: r.method, path: "/api/" + r.rest}
			if got.code != http.StatusTeapot || len(got.local) != 1 || got.local[0] != want {
				t.Errorf("answered %d %s, local routes got %+v, want %+v", got.code, got.body, got.local, want)
			}
			if calls := p.got(); len(calls) != 0 {
				t.Errorf("the station was called: %+v", calls)
			}
		})
	}
}

func TestStartingAnUpdateWithoutThePagesTokenIsRefusedHere(t *testing.T) {
	t.Parallel()
	for _, r := range updateStarts {
		t.Run(r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest)})
			if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestAStationMayNotUpdateThroughAnotherStation(t *testing.T) {
	t.Parallel()
	for _, r := range updateRoutes() {
		for name, id := range map[string]string{"another station": aID, "this station": selfID} {
			t.Run(r.method+" "+r.rest+" on "+name, func(t *testing.T) {
				t.Parallel()
				p := newPeer(t, http.StatusOK, `{}`)
				got := act(t, p.url, sent{method: r.method, path: under(id, r.rest), caller: bID, token: pageToken(r)})
				if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
					t.Errorf("answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
				}
			})
		}
	}
}

func TestAnOlderStationsRefusedUpdateStartSaysItNeedsAnUpdate(t *testing.T) {
	t.Parallel()
	for _, r := range updateStarts {
		t.Run(r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusForbidden, errorBody(t, server.MergeRefusedMessage))
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), token: mergeToken})
			wantRelayError(t, got, "Station needs an update for this")
		})
	}
}

func TestAStationsAnswerToAnUpdateReadComesBackAsItIs(t *testing.T) {
	t.Parallel()
	for _, r := range updateReads {
		for name, status := range map[string]int{"found": http.StatusOK, "not found": http.StatusNotFound} {
			t.Run(r.rest+" "+name, func(t *testing.T) {
				t.Parallel()
				p := newPeer(t, status, `{"from":"owner"}`)
				got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest)})
				if got.code != status || got.body != `{"from":"owner"}` {
					t.Errorf("answered %d %s, want the station's own %d", got.code, got.body, status)
				}
			})
		}
	}
}

func TestAnUpdateRouteOfAnOfflineStationSaysItIsOffline(t *testing.T) {
	t.Parallel()
	offline := testnet.DroppedURL(t)
	for _, r := range updateRoutes() {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			got := act(t, offline, sent{method: r.method, path: under(aID, r.rest), token: pageToken(r)})
			wantRelayError(t, got, "Station is offline")
		})
	}
}

// brew's output in a finished upgrade is longer than most answers.
func TestALargeUpgradeAnswerArrivesWhole(t *testing.T) {
	t.Parallel()
	answer := `{"output":"` + strings.Repeat("a", 200<<10) + `"}`
	for _, c := range []struct {
		status int
		send   sent
	}{
		{http.StatusOK, sent{method: http.MethodGet, path: under(aID, "update/upgrade")}},
		{http.StatusConflict, sent{method: http.MethodPost, path: under(aID, "update/restart"), token: mergeToken}},
	} {
		got := act(t, newPeer(t, c.status, answer).url, c.send)
		if got.code != c.status || got.body != answer {
			t.Errorf("%s %s answered %d with %d bytes, want %d with all %d", c.send.method, c.send.path, got.code, len(got.body), c.status, len(answer))
		}
	}
}
