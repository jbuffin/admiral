package relay_test

// Launch orders reads another station's lists through this one.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testnet"
)

type launchRead struct{ method, name, query, body string }

// The dirs body is spaced oddly and has an unknown field, so only an untouched copy matches.
const dirsBody = `{ "fleet":"their-work",  "harness":"claude","repo":"https://github.com/acme/x","later":1}`

func launchReads() map[string]launchRead {
	return map[string]launchRead{
		"station": {http.MethodGet, "station", "", ""},
		"dirs":    {http.MethodPost, "dirs", "", dirsBody},
		"skills":  {http.MethodGet, "skills", "fleet=their-work&harness=claude&dir=%2Fsrc%2Fa%26b", ""},
		"crew":    {http.MethodGet, "crew", "fleet=their-work&harness=claude", ""},
	}
}

func (c launchRead) at(station string) string {
	p := "/api/stations/" + station + "/launch-orders/" + c.name
	if c.query != "" {
		p += "?" + c.query
	}
	return p
}

func wantNoLocal(t *testing.T, bd *board) {
	t.Helper()
	if len(bd.local) != 0 {
		t.Errorf("served here: %+v", bd.local)
	}
}

func TestARelayedLaunchReadReachesTheChosenStationWithItsTokenAlone(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, c.at(bID), c.body,
				"Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser")
			if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
				t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
			want := seen{method: c.method, path: "/api/v1/launch-orders/" + c.name, query: c.query,
				authorization: "Bearer " + boardToken, body: c.body}
			if c.body != "" {
				want.contentType = "application/json"
			}
			if got := b.one(t); got != want {
				t.Errorf("the station got %+v, want %+v", got, want)
			}
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestARelayedLaunchReadIsAlsoUnderTheVersionedPath(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{bd.relay}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(testCtx(t), http.MethodGet,
		"/api/v1/stations/"+bID+"/launch-orders/station", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
		t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
	if got := b.one(t); got.path != "/api/v1/launch-orders/station" {
		t.Errorf("the station got %s", got.path)
	}
}

func TestARelayedLaunchReadKeepsTheStatusButNeverTheContentType(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const page = `<script>alert(1)</script>`
			b := newStation(t, answers(http.StatusConflict, "text/html", page))
			rec := newBoard(t, b).send(t, c.method, c.at(bID), c.body)
			if rec.Code != http.StatusConflict || rec.Body.String() != page {
				t.Errorf("answered %d %.200s, want the station's 409 and body", rec.Code, rec.Body)
			}
			if ct, sniff := rec.Header().Get("Content-Type"), rec.Header().Get("X-Content-Type-Options"); ct != "application/json" || sniff != "nosniff" {
				t.Errorf("served as %q, nosniff %q", ct, sniff)
			}
		})
	}
}

func TestALaunchReadForThisStationsOwnIDIsServedHere(t *testing.T) {
	t.Parallel()
	cases := launchReads()
	cases["dirs for an order"] = launchRead{http.MethodPost, "dirs", "", `{"fleet":"work","source":"gh","order_id":"12"}`}
	cases["dirs that is not JSON"] = launchRead{http.MethodPost, "dirs", "", `ahoy{`}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, c.at(selfID), c.body)
			if rec.Code != http.StatusTeapot {
				t.Errorf("answered %d %.200s, want the local route's answer", rec.Code, rec.Body)
			}
			want := seen{method: c.method, path: "/api/launch-orders/" + c.name, query: c.query, body: c.body}
			if len(bd.local) != 1 || bd.local[0] != want {
				t.Errorf("the local route got %+v, want %+v", bd.local, want)
			}
			b.none(t)
			bd.bystander.none(t)
		})
	}
}

func TestAnOwnLaunchReadWithNoLocalRoutesIsRefused(t *testing.T) {
	t.Parallel()
	bd := newBoard(t, okStation(t), func(r *relay.Relay) { r.Local = nil })
	wantError(t, bd.send(t, http.MethodGet, launchReads()["station"].at(selfID), ""), http.StatusServiceUnavailable)
}

func TestAStationMayNotReadLaunchListsThroughThisOne(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		for target, id := range map[string]string{"on to a third": bID, "to this station by ID": selfID} {
			t.Run(name+" "+target, func(t *testing.T) {
				t.Parallel()
				b := okStation(t)
				bd := newBoard(t, b)
				wantError(t, bd.send(t, c.method, c.at(id), c.body, "X-Test-Station", aID), http.StatusForbidden)
				b.none(t)
				wantNoLocal(t, bd)
			})
		}
	}
}

func TestALaunchReadForAnUnpairedStationIsNotFound(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			wantError(t, bd.send(t, c.method, c.at(strings.Repeat("c", 32)), c.body), http.StatusNotFound)
			b.none(t)
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestAJoiningStationIsNotAskedForLaunchLists(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b, func(r *relay.Relay) {
				stations := &paired{}
				stations.set(auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url})
				r.Stations = stations
			})
			msg := wantError(t, bd.send(t, c.method, c.at(bID), c.body), http.StatusServiceUnavailable)
			if !strings.Contains(msg, "join") {
				t.Errorf("the error %q doesn't say the station hasn't finished joining", msg)
			}
			b.none(t)
		})
	}
}

func TestAnOfflineStationsLaunchReadIsAGatewayError(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			offline := testnet.DroppedURL(t)
			bd := newBoard(t, &station{url: offline})
			msg := wantError(t, bd.send(t, c.method, c.at(bID), c.body), http.StatusBadGateway)
			if !strings.Contains(msg, "Barnacle") {
				t.Errorf("the error %q doesn't name the station", msg)
			}
		})
	}
}

func TestAStationRefusingTheTokenOnALaunchReadIsAGatewayError(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		for refusal, status := range map[string]int{"unauthorized": http.StatusUnauthorized, "forbidden": http.StatusForbidden} {
			t.Run(name+" "+refusal, func(t *testing.T) {
				t.Parallel()
				b := newStation(t, answers(status, "application/json", `{"error":"not paired"}`))
				msg := wantError(t, newBoard(t, b).send(t, c.method, c.at(bID), c.body), http.StatusBadGateway)
				if !strings.Contains(msg, "Barnacle") {
					t.Errorf("the error %q doesn't name the station", msg)
				}
			})
		}
	}
}

func TestALaunchReadsRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			elsewhere := okStation(t)
			b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, elsewhere.url+"/stolen", http.StatusTemporaryRedirect)
			})
			rec := newBoard(t, b).send(t, c.method, c.at(bID), c.body)
			if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" {
				t.Errorf("answered %d (Location %q), want the 307 alone", rec.Code, rec.Header().Get("Location"))
			}
			b.one(t)
			elsewhere.none(t)
		})
	}
}

func TestASlowStationsLaunchReadTimesOutOnce(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := hangs(t)
			bd := newBoard(t, b, func(r *relay.Relay) { r.Timeout, r.Deadline = picked, expiresOnArrival(t, b) })
			wantError(t, bd.send(t, c.method, c.at(bID), c.body), http.StatusGatewayTimeout)
			b.one(t)
		})
	}
}

func TestALaunchReadDoesNotUseTheSlowTimeout(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bd := newBoard(t, okStation(t), func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = time.Nanosecond, pastAtOnce })
			if rec := bd.send(t, c.method, c.at(bID), c.body); rec.Code != http.StatusOK {
				t.Errorf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
		})
	}
}

func TestALaunchReadsAnswerIsPassedWholeUpToItsCapAndRefusedOverIt(t *testing.T) {
	t.Parallel()
	for name, c := range launchReads() {
		limit := 1 << 20
		if c.name == "dirs" {
			limit = 8 << 20
		}
		for what, size := range map[string]int{"at the cap": limit, "over the cap": limit + 1} {
			t.Run(name+" "+what, func(t *testing.T) {
				t.Parallel()
				page := jsonOf(size)
				b := newStation(t, answers(http.StatusOK, "application/json", page))
				rec := newBoard(t, b).send(t, c.method, c.at(bID), c.body)
				if size > limit {
					msg := wantError(t, rec, http.StatusBadGateway)
					if !strings.Contains(msg, "Barnacle") {
						t.Errorf("the error %q doesn't name the station", msg)
					}
					return
				}
				if rec.Code != http.StatusOK || rec.Body.String() != page {
					t.Errorf("answered %d with %d bytes, want 200 with all %d", rec.Code, rec.Body.Len(), size)
				}
			})
		}
	}
}

func TestADirsBodyIsForwardedWholeUpToItsCapAndRefusedOverIt(t *testing.T) {
	t.Parallel()
	c := launchReads()["dirs"]
	t.Run("at the cap", func(t *testing.T) {
		t.Parallel()
		b := okStation(t)
		body := jsonOf(4 << 20)
		rec := newBoard(t, b).send(t, c.method, c.at(bID), body)
		if rec.Code != http.StatusOK {
			t.Fatalf("answered %d %.200s, want 200", rec.Code, rec.Body)
		}
		if got := b.one(t); got.body != body {
			t.Errorf("the station got %d bytes, want %d", len(got.body), len(body))
		}
	})
	t.Run("over the cap", func(t *testing.T) {
		t.Parallel()
		b := okStation(t)
		rec := newBoard(t, b).send(t, c.method, c.at(bID), jsonOf(4<<20+1))
		wantError(t, rec, http.StatusRequestEntityTooLarge)
		b.none(t)
	})
}

func TestAnUnreadableDirsCallIsNotForwarded(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"not JSON": `ahoy{`,
		"no body":  "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			wantError(t, bd.send(t, http.MethodPost, launchReads()["dirs"].at(bID), body), http.StatusBadRequest)
			b.none(t)
			bd.bystander.none(t)
			wantNoLocal(t, bd)
		})
	}
}

func TestADirsCallWithEmptyOrderFieldsIsForwarded(t *testing.T) {
	t.Parallel()
	const body = `{"fleet":"work","harness":"claude","source":"","order_id":""}`
	b := okStation(t)
	rec := newBoard(t, b).send(t, http.MethodPost, launchReads()["dirs"].at(bID), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d %.200s, want 200", rec.Code, rec.Body)
	}
	if got := b.one(t); got.body != body {
		t.Errorf("the station got %s, want %s", got.body, body)
	}
}

func TestOnlyTheFourLaunchReadsAreRelayed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]launchRead{
		"write the station": {http.MethodPost, "station", "", ""},
		"read dirs":         {http.MethodGet, "dirs", "", ""},
		"extra segment":     {http.MethodGet, "skills/extra", "", ""},
	} {
		for target, id := range map[string]string{"paired": bID, "own": selfID} {
			t.Run(name+" "+target, func(t *testing.T) {
				t.Parallel()
				b := okStation(t)
				bd := newBoard(t, b)
				wantError(t, bd.send(t, c.method, c.at(id), c.body), http.StatusNotFound, http.StatusMethodNotAllowed)
				b.none(t)
				wantNoLocal(t, bd)
			})
		}
	}
}

// The peer caps an install at five minutes, so the relay waits longer than a slow route's three.
func TestACommodoreInstallOnAnotherStationWaitsLongerThanASlowRoute(t *testing.T) {
	t.Parallel()
	const body = `{"fleet":"their-work","harness":"claude","action":"install"}`
	waited := func(method, path, body string) time.Duration {
		b := okStation(t)
		var got time.Duration
		bd := newBoard(t, b, func(r *relay.Relay) {
			r.Deadline = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				got = d
				return context.WithCancel(parent)
			}
		})
		if rec := bd.send(t, method, fleetPath(bID, path), body); rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d %.200s, want the station's 200", path, rec.Code, rec.Body)
		}
		b.one(t)
		return got
	}
	if slow := waited(http.MethodPost, "fleets/w/crew/draft", "{}"); slow != 3*time.Minute {
		t.Fatalf("a slow route waited %s, want 3m0s, so the install's wait is measured against it", slow)
	}
	// Under the browser's ten minutes, or its own timeout would answer before the relay's.
	if got := waited(http.MethodPost, "launch-orders/commodore", body); got <= 3*time.Minute || got >= 10*time.Minute {
		t.Errorf("the install waited %s, want over 3m0s and under 10m0s", got)
	}
}
