package auth_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

// known is r from a local program the lookup trusts; a request nobody checked is refused on Windows.
func known(r *http.Request) *http.Request {
	return r.WithContext(auth.WithCaller(r.Context(), auth.Known(true)))
}

// stranger is a request on this computer from a program that may not be trusted.
func stranger(method, target string, hdr map[string]string) req {
	return req{method: method, target: target, remote: loopback, host: "127.0.0.1:7420", hdr: hdr, caller: auth.Known(false)}
}

func TestAnUntrustedProgramOnThisComputerHasToPair(t *testing.T) {
	g := newRig(t)

	for name, r := range map[string]req{
		"a read":                    stranger("GET", "/api/ships", nil),
		"a change":                  stranger("POST", "/api/ships", nil),
		"a pairing code":            stranger("POST", "/api/v1/pairing-codes", nil),
		"a WebSocket":               stranger("GET", "/ws", map[string]string{"Upgrade": "websocket"}),
		"with an actor token":       stranger("GET", "/api/ships", map[string]string{"X-Admiral-Actor": "fake-actor-token"}),
		"with the page merge token": stranger("POST", "/api/ships/s/merge", map[string]string{"X-Admiral-Merge-Token": "fake-merge-token"}),
	} {
		if got := g.do(r).Code; got != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, got)
		}
	}
	page := g.do(stranger("GET", "/pair", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "doesn&#39;t recognize this browser") {
		t.Errorf("the pair page: %d %s, want it to say why it asks", page.Code, page.Body)
	}

	_, paired := g.redeem(stranger("POST", "/api/v1/pair", nil), g.mint(), "This browser")
	if paired.Token == "" {
		t.Fatal("an untrusted local program could not pair with a code")
	}
	r := stranger("GET", "/api/ships", bearer(paired.Token))
	if got := g.do(r).Code; got != http.StatusOK {
		t.Errorf("once paired: %d, want 200", got)
	}
	if got := g.lanStatus(paired.Token); got != http.StatusOK {
		t.Errorf("the same token over the LAN: %d, want 200", got)
	}
	if got := g.do(stranger("GET", "/api/ships", bearer(g.pairLAN()))).Code; got != http.StatusOK {
		t.Errorf("a LAN device's token from this computer: %d, want 200", got)
	}
}

func TestAConnectionNobodyCheckedIsTrustedOnlyWhereNothingSandboxedReachesIt(t *testing.T) {
	rq := httptest.NewRequest("GET", "/", nil)
	rq.RemoteAddr, rq.Host = loopback, "localhost:7420"
	for _, trusted := range []bool{true, false} {
		auth.UncheckedCallersTrusted(t, trusted)
		if got := auth.IsLocal(rq); got != trusted {
			t.Errorf("IsLocal = %v, want %v", got, trusted)
		}
	}
}

// lookups serves the rig with one Caller per connection that gives these answers in turn, the last one for good.
func (g *rig) lookups(h http.Handler, answers ...[2]bool) (*httptest.Server, *atomic.Int32) {
	var n atomic.Int32
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return auth.WithCaller(ctx, func() (bool, bool) {
			i := min(int(n.Add(1)), len(answers)) - 1
			return answers[i][0], answers[i][1]
		})
	}
	srv.Start()
	g.t.Cleanup(srv.Close)
	return srv, &n
}

func (g *rig) status(srv *httptest.Server, path string, hdr map[string]string) int {
	g.t.Helper()
	rq, err := http.NewRequest("GET", srv.URL+path, nil)
	if err != nil {
		g.t.Fatal(err)
	}
	for k, v := range hdr {
		rq.Header.Set(k, v)
	}
	// The server's own client, so both requests go over one kept-alive connection.
	resp, err := srv.Client().Do(rq)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestACallerIsLookedUpOnceAConnectionAndOnlyWhenItWouldBeLocal(t *testing.T) {
	g := newRig(t)
	srv, n := g.lookups(g.h, [2]bool{true, true})

	g.status(srv, "/api/ships", map[string]string{"X-Forwarded-For": "100.64.0.9", "Tailscale-User-Login": "fake@example.com"})
	g.status(srv, "/assets/x.js", nil)
	if got := n.Load(); got != 0 {
		t.Errorf("lookups for a proxied request and a static file: %d, want 0", got)
	}
	for range 2 {
		if got := g.status(srv, "/api/ships", nil); got != http.StatusOK {
			t.Errorf("a trusted caller: %d, want 200", got)
		}
	}
	if got := n.Load(); got != 1 {
		t.Errorf("lookups for two requests on one connection: %d, want 1", got)
	}
}

func TestALookupThatCannotTellRefusesThatRequestWhole(t *testing.T) {
	g := newRig(t)
	local := g.a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsLocal(r) {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	srv, _ := g.lookups(local, [2]bool{false, false}, [2]bool{true, true})
	token := g.pairLAN()

	// Let in by its token, the request stays untrusted for the handler, though a second look would now say otherwise.
	if got := g.status(srv, "/api/ships", bearer(token)); got != http.StatusForbidden {
		t.Errorf("the request the lookup couldn't tell: %d, want 403 from the handler", got)
	}
	if got := g.status(srv, "/api/ships", nil); got != http.StatusOK {
		t.Errorf("the next request: %d, want the caller looked up again and trusted", got)
	}
}

func TestTurningTheLANOffLeavesThisComputersPairedSockets(t *testing.T) {
	g := newRig(t)
	token := g.pairLAN()
	var cut error
	h := g.a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.a.CutLAN()
		cut = r.Context().Err()
	}))
	rq := httptest.NewRequest("GET", "/ws", nil)
	rq.RemoteAddr, rq.Host = loopback, "127.0.0.1:7420"
	rq.Header.Set("Upgrade", "websocket")
	rq.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, rq.WithContext(auth.WithCaller(rq.Context(), auth.Known(false))))

	if rec.Code != http.StatusOK || cut != nil {
		t.Errorf("status %d, socket after CutLAN: %v, want it open", rec.Code, cut)
	}
}
