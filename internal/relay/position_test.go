package relay_test

// A ship's open water position is written on the station that owns the ship.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testnet"
)

type call struct{ method, path, authorization, body string }

type owner struct {
	url   string
	calls chan call
}

func newOwner(t *testing.T, status int, answer string) *owner {
	t.Helper()
	o := &owner{calls: make(chan call, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		o.calls <- call{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), string(b)}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	o.url = srv.URL
	return o
}

func (o *owner) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-o.calls:
		t.Errorf("the station was called: %+v", c)
	default:
	}
}

// put sends a position write through the served API; local records what reaches this Admiral's own routes.
func put(t *testing.T, stationURL, path, body, caller string) (int, string, []call) {
	t.Helper()
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: stationURL, Token: "fake-token-call-a"})
	var local []call
	r := &relay.Relay{Self: selfID, Stations: stations,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
		Local: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			local = append(local, call{r.Method, r.URL.EscapedPath(), "", string(b)})
			w.WriteHeader(http.StatusTeapot)
			_, _ = io.WriteString(w, `{"error":"the local route's own answer"}`)
		})}
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{r}}).Handler()
	req := httptest.NewRequestWithContext(testCtx(t), http.MethodPut, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if caller != "" {
		req.Header.Set("X-Test-Station", caller)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String(), local
}

const position = `{"x":0.25,"y":0.75}`

func positionPath(station string) string {
	return "/api/v1/stations/" + station + "/ships/saltpaw/position"
}

func TestForwardsAPositionToTheOwningStationAndReturnsItsAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		answer string
	}{
		"saved":   {http.StatusOK, `{"position":{"x":0.25,"y":0.75}}`},
		"refused": {http.StatusNotFound, `{"error":"ship saltpaw not found"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := newOwner(t, c.status, c.answer)
			code, body, local := put(t, o.url, positionPath(aID), position, "")
			if code != c.status || strings.TrimSpace(body) != c.answer {
				t.Errorf("answered %d %s, want the station's %d %s", code, body, c.status, c.answer)
			}
			want := call{http.MethodPut, "/api/ships/saltpaw/position", "Bearer fake-token-call-a", position}
			select {
			case got := <-o.calls:
				got.path = strings.Replace(got.path, "/api/v1/", "/api/", 1)
				if got != want {
					t.Errorf("the station got %+v, want %+v", got, want)
				}
			default:
				t.Error("the station was not called")
			}
			if len(local) != 0 {
				t.Errorf("also written here: %+v", local)
			}
		})
	}
}

func TestAPositionForAnUnpairedStationIsNotFound(t *testing.T) {
	t.Parallel()
	o := newOwner(t, http.StatusOK, `{}`)
	code, body, local := put(t, o.url, positionPath(bID), position, "")
	if code != http.StatusNotFound || len(local) != 0 {
		t.Errorf("answered %d %s (local %+v), want 404 and nothing written", code, body, local)
	}
	o.none(t)
}

func TestAStationMayNotWriteThroughAnotherStation(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{"on to a third": aID, "to this station by ID": selfID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := newOwner(t, http.StatusOK, `{}`)
			code, body, local := put(t, o.url, positionPath(target), position, bID)
			if code != http.StatusForbidden || len(local) != 0 {
				t.Errorf("answered %d %s (local %+v), want 403 and nothing written", code, body, local)
			}
			o.none(t)
		})
	}
}

func TestAnOversizePositionIsNotForwarded(t *testing.T) {
	t.Parallel()
	o := newOwner(t, http.StatusOK, `{}`)
	code, body, _ := put(t, o.url, positionPath(aID), `{"x":0.25,"y":0.75,"pad":"`+strings.Repeat("p", 4096)+`"}`, "")
	if code != http.StatusRequestEntityTooLarge {
		t.Errorf("answered %d %.100s, want 413", code, body)
	}
	o.none(t)
}

func TestAPositionForThisStationsOwnIDIsSavedHere(t *testing.T) {
	t.Parallel()
	o := newOwner(t, http.StatusOK, `{}`)
	code, body, local := put(t, o.url, positionPath(selfID), position, "")
	if code != http.StatusTeapot || !strings.Contains(body, "the local route's own answer") {
		t.Errorf("answered %d %s, want the local route's answer", code, body)
	}
	want := call{method: http.MethodPut, path: "/api/ships/saltpaw/position", body: position}
	if len(local) != 1 || local[0] != want {
		t.Errorf("the local route got %+v, want %+v", local, want)
	}
	o.none(t)
}

func TestAnOfflineStationsPositionWriteFails(t *testing.T) {
	t.Parallel()
	offline := testnet.DroppedURL(t)
	code, body, local := put(t, offline, positionPath(aID), position, "")
	if code < http.StatusBadGateway || len(local) != 0 {
		t.Errorf("answered %d %s (local %+v), want a gateway error", code, body, local)
	}
}

func TestAStationsOversizeAnswerIsNotPassedOn(t *testing.T) {
	t.Parallel()
	o := newOwner(t, http.StatusOK, strings.Repeat("a", 1<<20))
	code, body, _ := put(t, o.url, positionPath(aID), position, "")
	if len(o.calls) != 1 || code == http.StatusNotImplemented || len(body) > 64<<10 {
		t.Errorf("%d calls, answered %d with %d bytes, want one call and at most 64 KiB back", len(o.calls), code, len(body))
	}
}

func TestASessionNameCannotSteerTheForwardToAnotherRoute(t *testing.T) {
	t.Parallel()
	o := newOwner(t, http.StatusOK, `{}`)
	const session = "..%2F..%2Fpairing-codes%3F"
	code, body, _ := put(t, o.url, "/api/v1/stations/"+aID+"/ships/"+session+"/position", position, "")
	if code == http.StatusNotImplemented {
		t.Fatalf("answered %d %s", code, body)
	}
	select {
	case got := <-o.calls:
		path := strings.Replace(got.path, "/api/v1/", "/api/", 1)
		if !strings.EqualFold(path, "/api/ships/"+session+"/position") {
			t.Errorf("the station was sent %s", got.path)
		}
	default:
		// Refusing the name outright is as good.
		if code < 400 || code >= 500 {
			t.Errorf("answered %d %s without calling the station, want a 4xx", code, body)
		}
	}
}

func TestAStationRefusingThisAdmiralsTokenDoesNotReadAsSignedOut(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"unauthorized": http.StatusUnauthorized, "forbidden": http.StatusForbidden} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := newOwner(t, status, `{"error":"not paired"}`)
			code, body, _ := put(t, o.url, positionPath(aID), position, "")
			if code != http.StatusBadGateway || !strings.Contains(body, `"error":"Station refused`) {
				t.Errorf("answered %d %s, want a 502 naming the station", code, body)
			}
		})
	}
}

func TestAnOwnPositionWithNoLocalRoutesIsRefused(t *testing.T) {
	t.Parallel()
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{
		&relay.Relay{Self: selfID, Stations: &paired{}}}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(testCtx(t), http.MethodPut, positionPath(selfID), strings.NewReader(position)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("answered %d %s, want 503", rec.Code, rec.Body)
	}
}
