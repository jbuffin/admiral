package relay_test

// A boarded ship's HTTP routes are answered by the station that runs it, through this one.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/testnet"
)

const (
	boardToken = "fake-token-station-b"
	otherToken = "fake-token-station-a"
)

type seen struct{ method, path, query, authorization, cookie, contentType, body string }

type station struct {
	url   string
	calls chan seen
	hung  chan struct{} // one send per call a hanging station is holding
}

func newStation(t *testing.T, answer http.HandlerFunc) *station {
	t.Helper()
	s := &station{calls: make(chan seen, 8), hung: make(chan struct{}, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.calls <- seen{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"),
			r.Header.Get("Cookie"), r.Header.Get("Content-Type"), string(b)}
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func answers(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func okStation(t *testing.T) *station {
	t.Helper()
	return newStation(t, answers(http.StatusOK, "application/json", `{"ok":true}`))
}

// hangs answers nothing until the caller gives up or the test ends.
func hangs(t *testing.T) *station {
	t.Helper()
	release := make(chan struct{})
	var s *station
	s = newStation(t, func(_ http.ResponseWriter, r *http.Request) {
		s.hung <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	return s
}

// hangsOnce holds the first call like hangs and answers any after it at once, so a retry is reported instead of waited on.
func hangsOnce(t *testing.T) *station {
	t.Helper()
	release := make(chan struct{})
	var calls atomic.Int32
	var s *station
	s = newStation(t, func(_ http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			return
		}
		s.hung <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	return s
}

// picked only tells which timeout the relay chose; no clock ever runs it out.
const picked = 7 * time.Second

// expiresOnArrival passes the relay's deadline once s has the call, so a slow machine can't pass it first.
func expiresOnArrival(t *testing.T, s *station) func(context.Context, time.Duration) (context.Context, context.CancelFunc) {
	return func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		if d != picked {
			t.Errorf("the call got a %s deadline, want the one the test set", d)
		}
		ctx, cancel := context.WithCancelCause(parent)
		go func() {
			select {
			case <-s.hung:
				cancel(context.DeadlineExceeded)
			case <-ctx.Done():
			}
		}()
		return ctx, func() { cancel(nil) }
	}
}

func (s *station) one(t *testing.T) seen {
	t.Helper()
	var got seen
	select {
	case got = <-s.calls:
	case <-testCtx(t).Done():
		t.Fatal("the station was not called")
	}
	if n := len(s.calls); n != 0 {
		t.Errorf("the station got %d more calls, want 1 in all", n)
	}
	return got
}

func (s *station) none(t *testing.T) {
	t.Helper()
	if n := len(s.calls); n != 0 {
		t.Errorf("the station got %d calls, first %.200v, want none", n, <-s.calls)
	}
}

// board is this Admiral, paired with the station b under bID and a bystander under aID.
type board struct {
	relay     *relay.Relay
	bystander *station
	local     []seen
	mux       *http.ServeMux
}

func newBoard(t *testing.T, b *station, set ...func(*relay.Relay)) *board {
	t.Helper()
	bd := &board{bystander: okStation(t), mux: http.NewServeMux()}
	stations := &paired{}
	stations.set(
		auth.PairedStation{ID: aID, Name: "Bystander", URL: bd.bystander.url, Token: otherToken},
		auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url, Token: boardToken})
	bd.relay = &relay.Relay{Self: selfID, Stations: stations,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
		Local: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			bd.local = append(bd.local, seen{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(body)})
			w.WriteHeader(http.StatusTeapot)
			_, _ = io.WriteString(w, `{"error":"the local route's own answer"}`)
		})}
	for _, f := range set {
		f(bd.relay)
	}
	bd.relay.Routes(bd.mux)
	return bd
}

func (bd *board) send(t *testing.T, method, path, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(testCtx(t), method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	bd.mux.ServeHTTP(rec, req)
	return rec
}

func shipRoute(station, rest string) string {
	return "/api/stations/" + station + "/ships/saltpaw/" + rest
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, statuses ...int) string {
	t.Helper()
	ok := false
	for _, s := range statuses {
		ok = ok || rec.Code == s
	}
	var body struct {
		Error string `json:"error"`
	}
	err := json.Unmarshal(rec.Body.Bytes(), &body)
	if !ok || err != nil || body.Error == "" || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("answered %d %q %.200s, want %v with a JSON error", rec.Code, rec.Header().Get("Content-Type"), rec.Body, statuses)
	}
	return body.Error
}

type relayed struct{ method, rest, body string }

func relayedRoutes() map[string]relayed {
	routes := map[string]relayed{
		"usage":       {http.MethodGet, "usage", ""},
		"sandbox off": {http.MethodPost, "sandbox-off", ""},
	}
	for prefix, boat := range map[string]string{"": "", "boat ": "crew/lookout/"} {
		routes[prefix+"conversation"] = relayed{http.MethodGet, boat + "conversation", ""}
		routes[prefix+"skills"] = relayed{http.MethodGet, boat + "skills", ""}
		routes[prefix+"messages"] = relayed{http.MethodPost, boat + "messages", `{"text":"ahoy"}`}
		routes[prefix+"interrupt"] = relayed{http.MethodPost, boat + "interrupt", ""}
		routes[prefix+"answer"] = relayed{http.MethodPost, boat + "answer", `{"card":"permission","reason":"permission:Bash","choice":"allow"}`}
	}
	return routes
}

func TestARelayedRouteReachesTheShipsStationWithItsTokenAlone(t *testing.T) {
	t.Parallel()
	for name, c := range relayedRoutes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, shipRoute(bID, c.rest), c.body,
				"Authorization", "Bearer fake-token-browser", "Cookie", "admiral=fake-cookie-browser")
			if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
				t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
			want := seen{method: c.method, path: "/api/v1/ships/saltpaw/" + c.rest, authorization: "Bearer " + boardToken, body: c.body}
			if c.body != "" {
				want.contentType = "application/json"
			}
			if got := b.one(t); got != want {
				t.Errorf("the station got %+v, want %+v", got, want)
			}
			bd.bystander.none(t)
			if len(bd.local) != 0 {
				t.Errorf("also served here: %+v", bd.local)
			}
		})
	}
}

func TestARelayedConversationKeepsItsQueryUnderTheVersionedPath(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{bd.relay}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(testCtx(t), http.MethodGet,
		"/api/v1/stations/"+bID+"/ships/saltpaw/conversation?before=r2%3Aab%26c", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d %.200s, want 200", rec.Code, rec.Body)
	}
	got := b.one(t)
	if got.path != "/api/v1/ships/saltpaw/conversation" || got.query != "before=r2%3Aab%26c" {
		t.Errorf("the station got %s?%s", got.path, got.query)
	}
}

func TestARelayedAnswerKeepsTheStatusButNeverTheContentType(t *testing.T) {
	t.Parallel()
	const page = `<script>alert(1)</script>`
	b := newStation(t, answers(http.StatusConflict, "text/html", page))
	rec := newBoard(t, b).send(t, http.MethodPost, shipRoute(bID, "messages"), `{"text":"ahoy"}`)
	if rec.Code != http.StatusConflict || rec.Body.String() != page {
		t.Errorf("answered %d %s, want the station's 409 and body", rec.Code, rec.Body)
	}
	if ct, sniff := rec.Header().Get("Content-Type"), rec.Header().Get("X-Content-Type-Options"); ct != "application/json" || sniff != "nosniff" {
		t.Errorf("served as %q, nosniff %q", ct, sniff)
	}
}

func TestAShipRouteForThisStationsOwnIDIsServedHere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		method, target, body string
		want                 seen
	}{
		"ship": {http.MethodGet, "conversation?before=a1", "",
			seen{method: http.MethodGet, path: "/api/ships/saltpaw/conversation", query: "before=a1"}},
		"crew boat": {http.MethodPost, "crew/lookout/messages", `{"text":"ahoy"}`,
			seen{method: http.MethodPost, path: "/api/ships/saltpaw/crew/lookout/messages", body: `{"text":"ahoy"}`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b)
			rec := bd.send(t, c.method, shipRoute(selfID, c.target), c.body)
			if rec.Code != http.StatusTeapot {
				t.Errorf("answered %d %s, want the local route's answer", rec.Code, rec.Body)
			}
			if len(bd.local) != 1 || bd.local[0] != c.want {
				t.Errorf("the local route got %+v, want %+v", bd.local, c.want)
			}
			b.none(t)
			bd.bystander.none(t)
		})
	}
}

// A local-only route behind the relay must see who called, or a trusted browser loses it and an untrusted program gains it.
func TestARelayedRequestKeepsWhetherItsCallerIsTrusted(t *testing.T) {
	t.Parallel()
	for name, trusted := range map[string]bool{"trusted": true, "untrusted": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var local, asked bool
			bd := newBoard(t, okStation(t), func(r *relay.Relay) {
				r.Local = http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
					asked, local = true, auth.IsLocal(req)
				})
			})
			ctx := auth.WithCaller(testCtx(t), auth.Known(trusted))
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, shipRoute(selfID, "conversation"), nil)
			req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:7420"

			bd.mux.ServeHTTP(httptest.NewRecorder(), req)

			if !asked || local != trusted {
				t.Errorf("local route asked = %v, saw a local request = %v, want %v", asked, local, trusted)
			}
		})
	}
}

func TestAnOwnShipRouteWithNoLocalRoutesIsRefused(t *testing.T) {
	t.Parallel()
	bd := newBoard(t, okStation(t), func(r *relay.Relay) { r.Local = nil })
	wantError(t, bd.send(t, http.MethodGet, shipRoute(selfID, "conversation"), ""), http.StatusServiceUnavailable)
}

func TestAStationMayNotUseARelayedShipRoute(t *testing.T) {
	t.Parallel()
	for name, c := range relayedRoutes() {
		for target, id := range map[string]string{"on to a third": bID, "to this station by ID": selfID} {
			t.Run(name+" "+target, func(t *testing.T) {
				t.Parallel()
				b := okStation(t)
				bd := newBoard(t, b)
				wantError(t, bd.send(t, c.method, shipRoute(id, c.rest), c.body, "X-Test-Station", aID), http.StatusForbidden)
				b.none(t)
				if len(bd.local) != 0 {
					t.Errorf("served here: %+v", bd.local)
				}
			})
		}
	}
}

func TestAShipRouteForAnUnpairedStationIsNotFound(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	wantError(t, bd.send(t, http.MethodGet, shipRoute(strings.Repeat("c", 32), "conversation"), ""), http.StatusNotFound)
	b.none(t)
	bd.bystander.none(t)
}

func TestAStationStillJoiningIsNotCalled(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]relayed{
		"conversation": {http.MethodGet, "conversation", ""},
		"messages":     {http.MethodPost, "messages", `{"text":"ahoy"}`},
		"position":     {http.MethodPut, "position", position},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			bd := newBoard(t, b, func(r *relay.Relay) {
				stations := &paired{}
				stations.set(auth.PairedStation{ID: bID, Name: "Barnacle", URL: b.url})
				r.Stations = stations
			})
			msg := wantError(t, bd.send(t, c.method, shipRoute(bID, c.rest), c.body), http.StatusServiceUnavailable)
			if !strings.Contains(msg, "join") {
				t.Errorf("the error %q doesn't say the station hasn't finished joining", msg)
			}
			b.none(t)
		})
	}
}

func TestADotNameCallsNoOne(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]string{
		"session .":  "%2E/conversation",
		"session ..": "%2E%2E/conversation",
		"boat .":     "saltpaw/crew/%2E/conversation",
		"boat ..":    "saltpaw/crew/%2E%2E/conversation",
	} {
		for target, id := range map[string]string{"paired": bID, "own": selfID} {
			t.Run(name+" "+target, func(t *testing.T) {
				t.Parallel()
				b := okStation(t)
				bd := newBoard(t, b)
				wantError(t, bd.send(t, http.MethodGet, "/api/stations/"+id+"/ships/"+path, ""), http.StatusNotFound)
				b.none(t)
				if len(bd.local) != 0 {
					t.Errorf("served here: %+v", bd.local)
				}
			})
		}
	}
}

func TestAShipOrBoatNameCannotSteerTheForwardToAnotherRoute(t *testing.T) {
	t.Parallel()
	const name = "..%2F..%2Fpairing-codes%3F"
	for what, rest := range map[string]string{
		"session": name + "/conversation",
		"boat":    "saltpaw/crew/" + name + "/conversation",
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			rec := newBoard(t, b).send(t, http.MethodGet, "/api/stations/"+bID+"/ships/"+rest, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
			}
			if got := b.one(t); !strings.EqualFold(got.path, "/api/v1/ships/"+rest) || got.query != "" {
				t.Errorf("the station was sent %s?%s", got.path, got.query)
			}
		})
	}
}

func TestAnUnlistedShipRouteCallsNoOne(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		method, rest string
		statuses     []int
	}{
		"boat usage":     {http.MethodGet, "crew/lookout/usage", []int{404}},
		"boat position":  {http.MethodPut, "crew/lookout/position", []int{404}},
		"extra segment":  {http.MethodGet, "conversation/extra", []int{404}},
		"write a read":   {http.MethodPost, "conversation", []int{404, 405}},
		"read a write":   {http.MethodGet, "messages", []int{404, 405}},
		"read the place": {http.MethodGet, "position", []int{404, 405}},
	} {
		for target, id := range map[string]string{"paired": bID, "own": selfID} {
			t.Run(name+" "+target, func(t *testing.T) {
				t.Parallel()
				b := okStation(t)
				bd := newBoard(t, b)
				wantError(t, bd.send(t, c.method, shipRoute(id, c.rest), ""), c.statuses...)
				b.none(t)
				if len(bd.local) != 0 {
					t.Errorf("served here: %+v", bd.local)
				}
			})
		}
	}
}

func TestAStationRefusingTheTokenOnAShipRouteIsAGatewayError(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"unauthorized": http.StatusUnauthorized, "forbidden": http.StatusForbidden} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(status, "application/json", `{"error":"not paired"}`))
			rec := newBoard(t, b).send(t, http.MethodGet, shipRoute(bID, "conversation"), "")
			if msg := wantError(t, rec, http.StatusBadGateway); !strings.Contains(msg, "Barnacle") {
				t.Errorf("the error %q doesn't name the station", msg)
			}
		})
	}
}

func TestAShipRoutesRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	elsewhere := okStation(t)
	b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.url+"/stolen", http.StatusTemporaryRedirect)
	})
	rec := newBoard(t, b).send(t, http.MethodPost, shipRoute(bID, "messages"), `{"text":"ahoy"}`)
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" {
		t.Errorf("answered %d (Location %q), want the 307 alone", rec.Code, rec.Header().Get("Location"))
	}
	b.one(t)
	elsewhere.none(t)
}

func TestAnOfflineStationsShipRouteIsAGatewayError(t *testing.T) {
	t.Parallel()
	offline := testnet.DroppedURL(t)
	bd := newBoard(t, &station{url: offline})
	msg := wantError(t, bd.send(t, http.MethodGet, shipRoute(bID, "conversation"), ""), http.StatusBadGateway)
	if !strings.Contains(msg, "Barnacle") {
		t.Errorf("the error %q doesn't name the station", msg)
	}
}

func TestASlowStationsShipRouteTimesOutOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		route relayed
		set   func(*relay.Relay)
	}{
		"messages": {relayed{http.MethodPost, "messages", `{"text":"ahoy"}`},
			func(r *relay.Relay) { r.Timeout = picked }},
		"answer": {relayed{http.MethodPost, "answer", `{"card":"permission"}`},
			func(r *relay.Relay) { r.AnswerTimeout = picked }},
		"stop, which may moor": {relayed{http.MethodPost, "stop", `{"moor":true}`},
			func(r *relay.Relay) { r.AnswerTimeout = picked }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := hangsOnce(t)
			expires := expiresOnArrival(t, b)
			var limited atomic.Bool
			deadline := func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				limited.Store(true)
				return expires(parent, d)
			}
			rec := newBoard(t, b, c.set, func(r *relay.Relay) { r.Deadline = deadline }).send(t, c.route.method, shipRoute(bID, c.route.rest), c.route.body)
			wantError(t, rec, http.StatusGatewayTimeout)
			b.one(t)
			if !limited.Load() {
				t.Error("the call did not take its limit from the relay's Deadline")
			}
		})
	}
}

func TestAnAnswerOutlastsTheOtherRoutesTimeout(t *testing.T) {
	t.Parallel()
	for name, rest := range map[string]string{"ship": "answer", "crew boat": "crew/lookout/answer"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(http.StatusOK, "application/json", `{"answered":true}`))
			bd := newBoard(t, b, func(r *relay.Relay) { r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce })
			rec := bd.send(t, http.MethodPost, shipRoute(bID, rest), `{"card":"permission"}`)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"answered":true}` {
				t.Errorf("answered %d %s, want the station's 200", rec.Code, rec.Body)
			}
		})
	}
}

// jsonOf is a valid one-field body of exactly size bytes.
func jsonOf(size int) string {
	return `{"text":"` + strings.Repeat("a", size-len(`{"text":""}`)) + `"}`
}

func TestABodyTheShipsStationWouldReadIsForwardedWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		rest string
		size int
	}{
		"messages": {"messages", 1 << 20},
		"answer":   {"answer", 64 << 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			body := jsonOf(c.size)
			rec := newBoard(t, b).send(t, http.MethodPost, shipRoute(bID, c.rest), body)
			if rec.Code != http.StatusOK {
				t.Fatalf("answered %d %.200s, want 200", rec.Code, rec.Body)
			}
			if got := b.one(t); got.body != body {
				t.Errorf("the station got %d bytes, want %d", len(got.body), len(body))
			}
		})
	}
}

func TestAnOversizeShipRouteBodyIsNotForwarded(t *testing.T) {
	t.Parallel()
	for _, rest := range []string{"messages", "answer", "interrupt"} {
		t.Run(rest, func(t *testing.T) {
			t.Parallel()
			b := okStation(t)
			rec := newBoard(t, b).send(t, http.MethodPost, shipRoute(bID, rest), jsonOf(32<<20))
			wantError(t, rec, http.StatusRequestEntityTooLarge)
			b.none(t)
		})
	}
}

func TestALongConversationPageArrivesWhole(t *testing.T) {
	t.Parallel()
	for name, rest := range map[string]string{"ship": "conversation", "crew boat": "crew/lookout/conversation"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// 200 items, the most a page holds, each with the longest text an item keeps.
			item := `{"kind":"assistant","text":"` + strings.Repeat("a", 64<<10) + `"}`
			page := `{"state":"ok","items":[` + strings.Repeat(item+",", 199) + item + `],"more":true}`
			b := newStation(t, answers(http.StatusOK, "application/json", page))
			rec := newBoard(t, b).send(t, http.MethodGet, shipRoute(bID, rest), "")
			if rec.Code != http.StatusOK || rec.Body.String() != page {
				t.Errorf("answered %d with %d bytes, want 200 with all %d", rec.Code, rec.Body.Len(), len(page))
			}
		})
	}
}

// stopList is a station that lists saltpaw waiting on stop t-1 and answers HTTP calls with post.
type stopList struct {
	*watched
	link  *link
	calls chan seen
	url   string
}

func saltpawFrame(whole bool, stopID string) string {
	ships := `{"station":"` + aID + `","session":"saltpaw","status":"standing_by","reason":"stop","stop_id":"` + stopID + `"}`
	frame := `{"type":"ships","ships":[` + ships + `]}`
	if whole {
		frame = complete(frame)
	}
	return frame
}

func stopStation(t *testing.T, post http.HandlerFunc, edit func(*relay.Relay)) *stopList {
	t.Helper()
	l := &stopList{calls: make(chan seen, 8)}
	f := newFakeStation(t, nil)
	f.posts = func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		l.calls <- seen{method: r.Method, path: r.URL.EscapedPath(), authorization: r.Header.Get("Authorization"), body: string(b)}
		post(w, r)
	}
	l.url = f.url
	l.watched = watch(t, f, edit)
	l.link = recv(t, l.ctx, f.links, "the station's connection")
	l.link.send <- saltpawFrame(true, "t-1")
	l.waitComplete([]string{aID}, nil)
	return l
}

func (l *stopList) sent() []seen {
	var all []seen
	for len(l.calls) > 0 {
		all = append(all, <-l.calls)
	}
	return all
}

var (
	permissionAnswer = relay.StopAnswer{StopID: "t-1", Reason: "permission:Bash", Choice: "allow"}
	turnAnswer       = relay.StopAnswer{StopID: "t-1", Reason: "stop", Text: "now the docs"}
)

func TestACrossedAnswerGoesToTheShipsStationWithItsCallToken(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer     relay.StopAnswer
		path, body string
	}{
		"permission": {permissionAnswer, "/api/v1/ships/saltpaw/answer", `{"card":"permission","choice":"allow","reason":"permission:Bash","stop_id":"t-1"}`},
		"finished":   {turnAnswer, "/api/v1/ships/saltpaw/next", `{"stop_id":"t-1","text":"now the docs"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := stopStation(t, answers(http.StatusOK, "application/json", `{"typed":true}`), nil)
			if err := l.r.AnswerStop(l.ctx, aID, "saltpaw", c.answer); err != nil {
				t.Fatalf("AnswerStop = %v, want nil", err)
			}
			got := l.sent()
			if len(got) != 1 || got[0].method != http.MethodPost || got[0].path != c.path || got[0].authorization != "Bearer fake-token-call-a" {
				t.Fatalf("the station got %+v, want one POST %s with its call token", got, c.path)
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(got[0].body), &body); err != nil {
				t.Fatalf("body %q: %v", got[0].body, err)
			}
			if b, _ := json.Marshal(body); string(b) != c.body {
				t.Errorf("body = %s, want %s", b, c.body)
			}
		})
	}
}

func TestACrossedAnswerTheStationRefusesSaysWhichStationAndWhy(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]relay.StopAnswer{"permission": permissionAnswer, "finished": turnAnswer} {
		for _, status := range []int{http.StatusBadRequest, http.StatusConflict, http.StatusInternalServerError} {
			t.Run(fmt.Sprintf("%s %d", name, status), func(t *testing.T) {
				t.Parallel()
				l := stopStation(t, answers(status, "application/json", `{"error":"the pane is busy"}`), nil)
				err := l.r.AnswerStop(l.ctx, aID, "saltpaw", answer)
				// A 409 may also read as a moved stop, which the card already words for the engineer.
				if err == nil || !(strings.Contains(err.Error(), "Station") && strings.Contains(err.Error(), "the pane is busy") ||
					status == http.StatusConflict && errors.Is(err, relay.ErrStopMoved)) {
					t.Errorf("AnswerStop = %v, want an error naming Station and what it said", err)
				}
				if n := len(l.sent()); n != 1 {
					t.Errorf("the station was called %d times, want once", n)
				}
			})
		}
	}
}

func TestACrossedAnswerToAStationThatIsGoneSaysItIsOffline(t *testing.T) {
	t.Parallel()
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Barnacle", URL: testnet.DroppedURL(t), Token: "fake-token-call-a"})
	r := &relay.Relay{Self: selfID, Stations: stations}
	err := r.AnswerStop(testCtx(t), aID, "saltpaw", permissionAnswer)
	if err == nil || !strings.Contains(err.Error(), "Barnacle is offline") {
		t.Errorf("AnswerStop = %v, want Barnacle is offline", err)
	}
}

func TestACrossedAnswerTheStationNeverAnswersTimesOutAndIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]relay.StopAnswer{"permission": permissionAnswer, "finished": turnAnswer} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := hangsOnce(t)
			var expire atomic.Pointer[func(context.Context, time.Duration) (context.Context, context.CancelFunc)]
			l := stopStation(t, func(w http.ResponseWriter, r *http.Request) {
				b.hung <- struct{}{}
				<-r.Context().Done()
			}, func(r *relay.Relay) {
				r.Timeout, r.AnswerTimeout = picked, picked
				r.Deadline = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
					if f := expire.Load(); f != nil && d == picked {
						return (*f)(ctx, d)
					}
					return context.WithTimeout(ctx, d)
				}
			})
			f := expiresOnArrival(t, b)
			expire.Store(&f)
			err := l.r.AnswerStop(l.ctx, aID, "saltpaw", answer)
			if err == nil || !strings.Contains(err.Error(), "Station did not answer in time") {
				t.Errorf("AnswerStop = %v, want Station did not answer in time", err)
			}
			if n := len(l.sent()); n != 1 {
				t.Errorf("the station was called %d times, want once", n)
			}
		})
	}
}

// An older station ignores stop_id on next, so the text goes only while its whole list still shows that stop.
func TestAFinishedTurnsTextIsNotSentOnceTheStationsListNoLongerShowsThatStop(t *testing.T) {
	t.Parallel()
	for name, frame := range map[string]string{
		"another stop": saltpawFrame(true, "t-2"),
		"back at work": complete(`{"type":"ships","ships":[{"station":"` + aID + `","session":"saltpaw","status":"underway"}]}`),
		"not listed":   complete(`{"type":"ships","ships":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := stopStation(t, answers(http.StatusOK, "application/json", `{"typed":true}`), nil)
			l.link.send <- frame
			l.link.send <- inboxFrame("mark") // frames arrive in order, so the list is in once this item is
			l.waitItems(aID + "/mark")
			err := l.r.AnswerStop(l.ctx, aID, "saltpaw", turnAnswer)
			if !errors.Is(err, relay.ErrStopMoved) {
				t.Errorf("AnswerStop = %v, want relay.ErrStopMoved", err)
			}
			if got := l.sent(); len(got) != 0 {
				t.Errorf("the station got %+v, want nothing", got)
			}
		})
	}
}

// A list that is not whole says nothing of whether the stop still stands, so the card has to stay open.
func TestAFinishedTurnsTextIsRefusedByNameWhileTheStationsListIsNotWhole(t *testing.T) {
	t.Parallel()
	for name, stopID := range map[string]string{"shows the stop": "t-1", "shows another": "t-2"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := stopStation(t, answers(http.StatusOK, "application/json", `{"typed":true}`), nil)
			l.link.send <- saltpawFrame(false, stopID)
			l.link.send <- inboxFrame("mark")
			l.waitItems(aID + "/mark")
			err := l.r.AnswerStop(l.ctx, aID, "saltpaw", turnAnswer)
			if err == nil || errors.Is(err, relay.ErrStopMoved) || !strings.Contains(err.Error(), "Station") {
				t.Errorf("AnswerStop = %v, want a failure naming Station that is not relay.ErrStopMoved", err)
			}
			if got := l.sent(); len(got) != 0 {
				t.Errorf("the station got %+v, want nothing", got)
			}
		})
	}
}

// The station's two answer routes word a passed stop differently, and both are the same refusal here.
func TestEitherRoutesPassedStopRefusalFromAStationIsErrStopMoved(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		says   string
		answer relay.StopAnswer
	}{
		"permission": {inbox.StopAnsweredSays("ship saltpaw"), permissionAnswer},
		"finished":   {inbox.ShipNoLongerWaitsSays("saltpaw"), turnAnswer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body, err := json.Marshal(map[string]string{"error": c.says})
			if err != nil {
				t.Fatal(err)
			}
			l := stopStation(t, answers(http.StatusConflict, "application/json", string(body)), nil)
			l.link.send <- saltpawFrame(true, "t-1")
			l.link.send <- inboxFrame("mark")
			l.waitItems(aID + "/mark")
			if err := l.r.AnswerStop(l.ctx, aID, "saltpaw", c.answer); !errors.Is(err, relay.ErrStopMoved) {
				t.Errorf("AnswerStop = %v, want relay.ErrStopMoved", err)
			}
			if n := len(l.sent()); n != 1 {
				t.Errorf("the station was called %d times, want once", n)
			}
		})
	}
}

func TestACrossedItemAnswerGoesToTheShipsStationWithItsCallToken(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"answer", "submit", "discard", "findings"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			const reply = `{"answered":"q-1","action":"COMMENT","invalid_target":true}`
			l := stopStation(t, answers(http.StatusOK, "application/json", reply), nil)
			got, err := l.r.AnswerItem(l.ctx, aID, "saltpaw", "q-1", action, []byte(`{"event":"COMMENT"}`))
			if err != nil || string(got) != reply {
				t.Fatalf("AnswerItem = %s, %v, want the station's answer", got, err)
			}
			want := seen{method: http.MethodPost, path: "/api/v1/inbox/saltpaw/q-1/" + action, authorization: "Bearer fake-token-call-a", body: `{"event":"COMMENT"}`}
			if sent := l.sent(); len(sent) != 1 || sent[0] != want {
				t.Errorf("the station got %+v, want %+v once", sent, want)
			}
		})
	}
}

func TestACrossedItemAnswerTheStationRefusesNamesIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status   int
		body     string
		answered bool
		says     string
	}{
		"already answered": {http.StatusConflict, `{"error":"item q-1 is already answered"}`, true, "already answered"},
		"a bad choice":     {http.StatusBadRequest, `{"error":"that is not one of the options"}`, false, "that is not one of the options"},
		"being answered":   {http.StatusConflict, `{"error":"item q-1 is being answered"}`, false, "being answered"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := stopStation(t, answers(c.status, "application/json", c.body), nil)
			_, err := l.r.AnswerItem(l.ctx, aID, "saltpaw", "q-1", "answer", []byte(`{}`))
			if err == nil || !strings.Contains(err.Error(), "Station") || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("AnswerItem = %v, want a refusal naming Station and saying %q", err, c.says)
			}
			if got := errors.Is(err, relay.ErrItemAnswered); got != c.answered {
				t.Errorf("AnswerItem = %v, ErrItemAnswered = %t, want %t", err, got, c.answered)
			}
			if n := len(l.sent()); n != 1 {
				t.Errorf("the station was called %d times, want once", n)
			}
		})
	}
}

func TestACrossedItemAnswerToAStationThatIsGoneSaysItIsOffline(t *testing.T) {
	t.Parallel()
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Barnacle", URL: testnet.DroppedURL(t), Token: "fake-token-call-a"})
	r := &relay.Relay{Self: selfID, Stations: stations}
	_, err := r.AnswerItem(testCtx(t), aID, "saltpaw", "q-1", "answer", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "Barnacle is offline") {
		t.Errorf("AnswerItem = %v, want Barnacle is offline", err)
	}
}

func TestACrossedItemAnswerTheStationNeverAnswersTimesOutAndIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"answer", "submit", "discard", "findings"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			b := hangsOnce(t)
			var expire atomic.Pointer[func(context.Context, time.Duration) (context.Context, context.CancelFunc)]
			l := stopStation(t, func(w http.ResponseWriter, r *http.Request) {
				b.hung <- struct{}{}
				<-r.Context().Done()
			}, func(r *relay.Relay) {
				r.Timeout, r.AnswerTimeout = time.Hour, picked
				r.Deadline = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
					if f := expire.Load(); f != nil && d == picked {
						return (*f)(ctx, d)
					}
					return context.WithTimeout(ctx, d)
				}
			})
			f := expiresOnArrival(t, b)
			expire.Store(&f)
			_, err := l.r.AnswerItem(l.ctx, aID, "saltpaw", "q-1", action, []byte(`{}`))
			if err == nil || !strings.Contains(err.Error(), "Station did not answer in time") {
				t.Errorf("AnswerItem = %v, want Station did not answer in time", err)
			}
			if n := len(l.sent()); n != 1 {
				t.Errorf("the station was called %d times, want once", n)
			}
		})
	}
}

func TestACrossedItemAnswerReachesNoRouteButTheItemsOwn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ station, session, item, action string }{
		"a dot item":          {aID, "saltpaw", ".", "answer"},
		"a dot dot item":      {aID, "saltpaw", "..", "answer"},
		"no item":             {aID, "saltpaw", "", "answer"},
		"a dot dot session":   {aID, "..", "q-1", "answer"},
		"Admiral's own inbox": {aID, "_admiral", "q-1", "answer"},
		"another action":      {aID, "saltpaw", "q-1", "launch"},
		"a station not here":  {bID, "saltpaw", "q-1", "answer"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := stopStation(t, answers(http.StatusOK, "application/json", `{}`), nil)
			if _, err := l.r.AnswerItem(l.ctx, c.station, c.session, c.item, c.action, []byte(`{}`)); err == nil {
				t.Error("AnswerItem = nil, want it refused")
			}
			if sent := l.sent(); len(sent) != 0 {
				t.Errorf("the station got %+v, want nothing", sent)
			}
		})
	}
	t.Run("a slash in the item stays in it", func(t *testing.T) {
		t.Parallel()
		l := stopStation(t, answers(http.StatusOK, "application/json", `{}`), nil)
		_, _ = l.r.AnswerItem(l.ctx, aID, "saltpaw", "q/../../x", "answer", []byte(`{}`))
		for _, s := range l.sent() {
			if s.path != "/api/v1/inbox/saltpaw/q%2F..%2F..%2Fx/answer" {
				t.Errorf("the station got %s, want the item escaped", s.path)
			}
		}
	})
}
