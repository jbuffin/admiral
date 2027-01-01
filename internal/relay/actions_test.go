package relay_test

// An action on another station's ship or Inbox item is carried to the station that owns it.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

const mergeToken = "fake-token-merge"

type request struct{ method, path, query, authorization, mergeToken, body string }

type peer struct {
	url   string
	calls chan request
}

func newPeer(t *testing.T, status int, answer string) *peer {
	t.Helper()
	p := &peer{calls: make(chan request, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.calls <- request{r.Method, strings.Replace(r.URL.EscapedPath(), "/api/v1/", "/api/", 1), r.URL.RawQuery,
			r.Header.Get("Authorization"), r.Header.Get(server.MergeTokenHeader), string(b)}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	p.url = srv.URL
	return p
}

func (p *peer) got() []request {
	var all []request
	for {
		select {
		case r := <-p.calls:
			all = append(all, r)
		default:
			return all
		}
	}
}

type sent struct{ method, path, body, caller, token string }

type reply struct {
	code  int
	body  string
	local []request
}

// act sends one request to an Admiral paired with the peer, whose merge guard wants the merge token.
func act(t *testing.T, stationURL string, s sent) reply {
	t.Helper()
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: stationURL, Token: "fake-token-call-a"})
	var out reply
	r := &relay.Relay{Self: selfID, Stations: stations,
		Links:     &links{list: [][]auth.FleetRef{{fleetOn(selfID, "alpha"), fleetOn(aID, "delta")}}},
		Recents:   &recents{},
		HasFleet:  func(key string) bool { return key == "alpha" },
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") },
		MergeGuard: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(server.MergeTokenHeader) != mergeToken {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				next.ServeHTTP(w, r)
			})
		},
		Local: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			out.local = append(out.local, request{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(b)})
			w.WriteHeader(http.StatusTeapot)
		})}
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{r}}).Handler()
	req := httptest.NewRequestWithContext(testCtx(t), s.method, s.path, strings.NewReader(s.body))
	if s.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.caller != "" {
		req.Header.Set("X-Test-Station", s.caller)
	}
	if s.token != "" {
		req.Header.Set(server.MergeTokenHeader, s.token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out.code, out.body = rec.Code, rec.Body.String()
	return out
}

func under(station, rest string) string { return "/api/v1/stations/" + station + "/" + rest }

type route struct{ method, rest string }

var actionRoutes = []route{
	{http.MethodPost, "ships/saltpaw/ready-seen"},
	{http.MethodPost, "ships/saltpaw/input-seen"},
	{http.MethodPost, "ships/saltpaw/seen"},
	{http.MethodPost, "ships/saltpaw/dismiss"},
	{http.MethodPost, "ships/saltpaw/unfollow"},
	{http.MethodPost, "ships/saltpaw/wake"},
	{http.MethodPost, "ships/saltpaw/resume"},
	{http.MethodPost, "ships/saltpaw/relaunch"},
	{http.MethodPost, "ships/saltpaw/answer-review"},
	{http.MethodPost, "ships/saltpaw/fix"},
	{http.MethodPost, "ships/saltpaw/next"},
	{http.MethodPost, "ships/saltpaw/rereview"},
	{http.MethodPost, "ships/saltpaw/pr/rerequest"},
	{http.MethodPost, "ships/saltpaw/stop"},
	{http.MethodPost, "ships/saltpaw/return"},
	{http.MethodPost, "ships/saltpaw/commodore"},
	{http.MethodGet, "ships/saltpaw/findings"},
	{http.MethodGet, "ships/saltpaw/pr"},
	{http.MethodGet, "ships/saltpaw/stack"},
	{http.MethodPost, "inbox/saltpaw/q-1/answer"},
	{http.MethodPost, "inbox/saltpaw/q-1/submit"},
	{http.MethodPost, "inbox/saltpaw/q-1/discard"},
	{http.MethodPost, "inbox/saltpaw/q-1/findings"},
	{http.MethodPost, "inbox/saltpaw/q-1/remove"},
	{http.MethodPost, "inbox/_chat-saltpaw/q-1/remove"},
	{http.MethodPost, "inbox/_admiral/n-1/answer"},
	{http.MethodPost, "inbox/_admiral/n-1/remove"},
	{http.MethodPost, "inbox/_admiral/n-1/crew-notes/retry"},
	{http.MethodPost, "inbox/_admiral/n-1/crew-notes/accept"},
	{http.MethodPost, "inbox/_admiral/n-1/crew-notes/undo"},
	{http.MethodPost, "inbox/_admiral/n-1/crew-member"},
	{http.MethodPost, "inbox/_admiral/n-1/mission"},
	{http.MethodPost, "inbox/_admiral/n-1/allow-rules"},
	{http.MethodPost, "inbox/_admiral/n-1/launch"},
	{http.MethodPost, "inbox/_admiral/n-1/dismiss"},
	{http.MethodPost, "inbox/_admiral/n-1/create"},
	{http.MethodGet, "inbox/_admiral/n-1/event"},
	{http.MethodGet, "inbox/_admiral/n-1/conversation"},
}

var mergeGuarded = []route{
	{http.MethodPost, "ships/saltpaw/merge"},
	{http.MethodPut, "ships/saltpaw/auto-merge"},
	{http.MethodPut, "ships/saltpaw/merge-method"},
	{http.MethodPost, "ships/saltpaw/update-branch"},
	{http.MethodPost, "ships/saltpaw/ready-for-review"},
	{http.MethodPost, "ships/saltpaw/stack"},
}

// forwarded checks the owning station got exactly this request and its answer came back.
func forwarded(t *testing.T, p *peer, got reply, r route, query, body string) {
	t.Helper()
	if got.code != http.StatusAccepted || strings.TrimSpace(got.body) != `{"from":"owner"}` {
		t.Errorf("answered %d %s, want the station's own 202", got.code, got.body)
	}
	want := request{method: r.method, path: "/api/" + r.rest, query: query, authorization: "Bearer fake-token-call-a", body: body}
	if calls := p.got(); len(calls) != 1 || calls[0] != want {
		t.Errorf("the station got %+v, want only %+v", calls, want)
	}
	if len(got.local) != 0 {
		t.Errorf("also done here: %+v", got.local)
	}
}

func TestForwardsAShipOrInboxActionToTheOwningStation(t *testing.T) {
	t.Parallel()
	for _, r := range actionRoutes {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusAccepted, `{"from":"owner"}`)
			body := ""
			if r.method != http.MethodGet {
				body = `{"n":1}`
			}
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest) + "?pr=a%2Fb&n=2", body: body})
			forwarded(t, p, got, r, "pr=a%2Fb&n=2", body)
		})
	}
}

func TestAMergingActionPassesThisStationsMergeGuardAndForwardsNoMergeToken(t *testing.T) {
	t.Parallel()
	for _, r := range mergeGuarded {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusAccepted, `{"from":"owner"}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), body: `{"on":true}`, token: mergeToken})
			forwarded(t, p, got, r, "", `{"on":true}`)
		})
	}
}

func TestAMergingActionTheMergeGuardRefusesNeverReachesTheStation(t *testing.T) {
	t.Parallel()
	for _, r := range mergeGuarded {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), body: `{"on":true}`})
			if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestOnlyListedActionsAreForwarded(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]route{
		"a kind-specific route on a ship's item": {http.MethodPost, "inbox/saltpaw/q-1/no-such-action"},
		"a ship-only route on Admiral's item":    {http.MethodPost, "inbox/_admiral/n-1/stop"},
		"the ship list":                          {http.MethodGet, "ships"},
		"the outcomes":                           {http.MethodGet, "outcomes"},
		"marking the Inbox seen":                 {http.MethodPost, "inbox/viewed"},
		"resuming every lost ship":               {http.MethodPost, "lost/resume"},
		"a read sent as a write":                 {http.MethodPost, "ships/saltpaw/findings"},
		"a write sent as a read":                 {http.MethodGet, "ships/saltpaw/stop"},
		"posting the update check":               {http.MethodPost, "update"},
		"reading the restart":                    {http.MethodGet, "update/restart"},
		"a path below the upgrade":               {http.MethodPost, "update/upgrade/extra"},
		"another update path":                    {http.MethodGet, "update/check"},
		"the retired per-note answer":            {http.MethodPost, "inbox/_admiral/n-1/crew-notes"},
		"the retired per-note dismiss":           {http.MethodPost, "inbox/_admiral/n-1/crew-notes/note-1/dismiss"},
		"the retired consolidation answer":       {http.MethodPost, "inbox/_admiral/n-1/consolidation"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), token: mergeToken})
			// ServeMux itself answers 405 for a listed path under another method.
			refused := got.code == http.StatusNotFound || got.code == http.StatusMethodNotAllowed
			if calls := p.got(); !refused || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 404 or 405 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestAShipRouteNamingAdmiralsOwnSessionIsRefused(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]route{
		"a ship action":          {http.MethodPost, "ships/_admiral/stop"},
		"a ship read":            {http.MethodGet, "ships/_admiral/findings"},
		"a ship in capitals":     {http.MethodGet, "ships/_ADMIRAL/pr"},
		"a crew boat":            {http.MethodGet, "ships/_admiral/crew/x/conversation"},
		"an item named _admiral": {http.MethodPost, "inbox/_admiral/_admiral/remove"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest)})
			if calls := p.got(); got.code != http.StatusNotFound || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 404 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestAnActionForThisStationsOwnIDIsDoneHere(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]route{
		"an Inbox action":                {http.MethodPost, "inbox/saltpaw/q-1/answer"},
		"an Admiral-made item's action":  {http.MethodPost, "inbox/_admiral/n-1/launch"},
		"an Admiral-made item's reading": {http.MethodGet, "inbox/_admiral/n-1/conversation"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: r.method, path: under(selfID, r.rest) + "?n=2", body: `{"n":1}`})
			want := request{method: r.method, path: "/api/" + r.rest, query: "n=2", body: `{"n":1}`}
			if got.code != http.StatusTeapot || len(got.local) != 1 || got.local[0] != want {
				t.Errorf("answered %d %s, local routes got %+v, want %+v", got.code, got.body, got.local, want)
			}
			if calls := p.got(); len(calls) != 0 {
				t.Errorf("the station was called: %+v", calls)
			}
		})
	}
}

func TestAStationMayNotActThroughAnotherStation(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]string{
		"an Inbox action by own ID":     under(selfID, "inbox/saltpaw/q-1/answer"),
		"an Admiral-made item's launch": under(aID, "inbox/_admiral/n-1/launch"),
		"a merge with the token":        under(aID, "ships/saltpaw/merge"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: http.MethodPost, path: path, caller: bID, token: mergeToken})
			if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestADotSegmentCannotSteerAForwardedAction(t *testing.T) {
	t.Parallel()
	for name, rest := range map[string]string{
		"a dot Inbox session": "inbox/%2E%2E/q-1/remove",
		"a dot item":          "inbox/saltpaw/%2E/remove",
		"a dot-dot item":      "inbox/saltpaw/%2E%2E/remove",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			got := act(t, p.url, sent{method: http.MethodPost, path: under(aID, rest)})
			if calls := p.got(); got.code != http.StatusNotFound || len(calls) != 0 || len(got.local) != 0 {
				t.Errorf("answered %d %s (station %+v, local %+v), want 404 and nothing done", got.code, got.body, calls, got.local)
			}
		})
	}
}

func TestAnItemIDCannotSteerTheForwardToAnotherRoute(t *testing.T) {
	t.Parallel()
	p := newPeer(t, http.StatusOK, `{}`)
	const rest = "inbox/saltpaw/..%2F..%2Fpairing-codes%3F/remove"
	got := act(t, p.url, sent{method: http.MethodPost, path: under(aID, rest)})
	calls := p.got()
	// Refusing the ID outright is as good as forwarding it still escaped.
	if len(calls) == 0 {
		if got.code < 400 || got.code >= 500 {
			t.Errorf("answered %d %s without calling the station, want a 4xx", got.code, got.body)
		}
		return
	}
	if !strings.EqualFold(calls[0].path, "/api/"+rest) {
		t.Errorf("the station was sent %s", calls[0].path)
	}
}

func TestALargeAnswerFromTheStationArrivesWhole(t *testing.T) {
	t.Parallel()
	answer := `{"body":"` + strings.Repeat("a", 200<<10) + `"}`
	p := newPeer(t, http.StatusOK, answer)
	got := act(t, p.url, sent{method: http.MethodGet, path: under(aID, "ships/saltpaw/pr")})
	if got.code != http.StatusOK || got.body != answer {
		t.Errorf("answered %d with %d bytes, want 200 with all %d", got.code, len(got.body), len(answer))
	}
}

func TestADraftingEndedConversationPageArrivesWholeAndOtherAnswersAreCapped(t *testing.T) {
	t.Parallel()
	page := `{"body":"` + strings.Repeat("a", 200<<10) + `"}`
	for name, c := range map[string]struct {
		rest string
		code int
	}{
		"a conversation page": {"inbox/_admiral/n-1/conversation", http.StatusOK},
		"an event":            {"inbox/_admiral/n-1/event", http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, page)
			got := act(t, p.url, sent{method: http.MethodGet, path: under(aID, c.rest)})
			if got.code != c.code || (c.code == http.StatusOK && got.body != page) {
				t.Errorf("answered %d with %d bytes, want %d", got.code, len(got.body), c.code)
			}
		})
	}
}

// A refused mission comes back with the fields read from it, which the editor opens on.
func TestARefusedMissionsFieldsArriveWhole(t *testing.T) {
	t.Parallel()
	answer := `{"error":"not kept","fields":{"procedure":"` + strings.Repeat("a", 200<<10) + `"}}`
	p := newPeer(t, http.StatusConflict, answer)
	got := act(t, p.url, sent{method: http.MethodPost, path: under(aID, "inbox/_admiral/n-1/mission")})
	if got.code != http.StatusConflict || got.body != answer {
		t.Errorf("answered %d with %d bytes, want 409 with all %d", got.code, len(got.body), len(answer))
	}
}

func TestAnAnswerOverTheCapFailsInsteadOfBeingCut(t *testing.T) {
	t.Parallel()
	p := newPeer(t, http.StatusOK, strings.Repeat("a", 32<<20))
	got := act(t, p.url, sent{method: http.MethodGet, path: under(aID, "ships/saltpaw/pr")})
	if got.code != http.StatusBadGateway || len(got.body) > 1<<10 {
		t.Errorf("answered %d with %d bytes, want a 502 and no part of the answer", got.code, len(got.body))
	}
}

func TestARequestBodyIsForwardedUpToOneMiB(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		size, code, calls int
	}{
		"under": {900 << 10, http.StatusOK, 1},
		"over":  {1<<20 + 1, http.StatusRequestEntityTooLarge, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			body := strings.Repeat("p", c.size)
			got := act(t, p.url, sent{method: http.MethodPost, path: under(aID, "inbox/saltpaw/q-1/findings"), body: body})
			calls := p.got()
			if got.code != c.code || len(calls) != c.calls {
				t.Fatalf("answered %d %.100s after %d calls, want %d after %d", got.code, got.body, len(calls), c.code, c.calls)
			}
			if c.calls == 1 && calls[0].body != body {
				t.Errorf("the station got %d bytes, want all %d", len(calls[0].body), len(body))
			}
		})
	}
}

// The owner may take minutes, so a relay that gave up sooner would report a merge, review or wake that happens as failed.
func TestOnlyASlowActionOutlastsTheOtherRoutesTimeout(t *testing.T) {
	t.Parallel()
	slow := map[route]bool{}
	for _, rest := range []string{"ships/saltpaw/commodore", "ships/saltpaw/answer-review", "ships/saltpaw/fix",
		"ships/saltpaw/rereview", "ships/saltpaw/stop", "ships/saltpaw/return", "ships/saltpaw/wake", "ships/saltpaw/resume", "ships/saltpaw/relaunch", "inbox/saltpaw/q-1/submit", "inbox/saltpaw/q-1/discard",
		"inbox/_admiral/n-1/launch", "inbox/_admiral/n-1/create"} {
		slow[route{http.MethodPost, rest}] = true
	}
	for _, r := range mergeGuarded {
		slow[r] = true
	}
	all := append([]route{{http.MethodPut, "ships/saltpaw/position"}}, actionRoutes...)
	for _, r := range append(all, mergeGuarded...) {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusOK, `{}`)
			stations := &paired{}
			stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: p.url, Token: "fake-token-call-a"})
			// A limit already spent: only a route with the longer one gets an answer.
			h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{&relay.Relay{Self: selfID, Stations: stations,
				MergeGuard: func(next http.Handler) http.Handler { return next },
				Timeout:    time.Nanosecond,
				Deadline:   pastAtOnce}}}).Handler()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(testCtx(t), r.method, under(aID, r.rest), strings.NewReader(`{}`)))
			want := http.StatusGatewayTimeout
			if slow[r] {
				want = http.StatusOK
			}
			if rec.Code != want {
				t.Errorf("answered %d %s, want %d", rec.Code, rec.Body, want)
			}
		})
	}
}

func TestAStationsCacheControlComesBackWithItsAnswer(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: srv.URL, Token: "fake-token-call-a"})
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{&relay.Relay{Self: selfID, Stations: stations}}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(testCtx(t), http.MethodGet, under(aID, "ships/saltpaw/pr"), nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("answered %d with Cache-Control %q, want the station's no-store", rec.Code, got)
	}
}

// pastAtOnce has a nanosecond limit expire already: a coarse timer can let it outlast the call.
func pastAtOnce(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d == time.Nanosecond {
		return context.WithDeadline(ctx, time.Time{})
	}
	return context.WithTimeout(ctx, d)
}
