package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
)

type guarded struct{}

func (guarded) Routes(mux *http.ServeMux) {
	ok := func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("data")) }
	mux.HandleFunc("GET /api/ships/{session}/conversation", ok)
	mux.HandleFunc("GET /ws/bridge/{rest...}", ok)
}

func (guarded) Connected(*server.Client) {}

// An encoded slash stays inside one mux segment, so the auth exemption must not read the decoded path.
func TestAnUnpairedDeviceReachesOnlyTheStaticShell(t *testing.T) {
	a, err := auth.New(t.TempDir(), "7420")
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{
		"index.html":     {Data: []byte("old")},
		"app/index.html": {Data: []byte("shell")},
		"sw.js":          {Data: []byte("sw")},
		"assets/x.js":    {Data: []byte("js")},
	}
	h := a.Middleware((&server.Server{UI: ui, Modules: []server.Module{guarded{}}}).Handler())
	get := func(target string) int {
		r := httptest.NewRequest("GET", target, nil)
		r.RemoteAddr = "192.168.1.20:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	for _, p := range []string{"/app/", "/app/inbox", "/assets/x.js", "/sw.js"} {
		if got := get(p); got != 200 {
			t.Errorf("GET %s unpaired: %d, want 200", p, got)
		}
	}
	for _, p := range []string{
		"/api/ships/..%2F..%2F..%2Fapp%2Fx/conversation",
		"/api/v1/ships/..%2F..%2F..%2F..%2Fapp%2Fx/conversation",
		"/ws/bridge/..%2F..%2Fapp%2Fx",
		"/api%2F..%2Fapp/x",
	} {
		if got := get(p); got != 401 {
			t.Errorf("GET %s unpaired: %d, want 401", p, got)
		}
	}
}

// The page is open to all, so only a browser Admiral knows gets the token that merges.
func TestOnlyAKnownBrowsersPageCarriesTheMergeToken(t *testing.T) {
	a, err := auth.New(t.TempDir(), "7420")
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"app/index.html": {Data: []byte("<head></head>shell")}}
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.Handle("/", (&server.Server{UI: ui, Known: auth.KnownBrowser}).Handler())
	h := a.Middleware(mux)
	do := func(remote, method, target, body, cookie string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.RemoteAddr, r.Host = remote, "127.0.0.1:7420"
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r.WithContext(auth.WithCaller(r.Context(), auth.Known(trusted))))
		return rec
	}
	const lan, here = "192.168.1.20:5000", "127.0.0.1:5000"
	var minted struct{ Code string }
	if err := json.Unmarshal(do(here, "POST", "/api/pairing-codes", "", "", true).Body.Bytes(), &minted); err != nil {
		t.Fatal(err)
	}
	paired := do(lan, "POST", "/api/v1/pair", `{"code":"`+minted.Code+`","cookie":true}`, "", false).Result().Cookies()
	if len(paired) != 1 {
		t.Fatalf("pairing set cookies %v", paired)
	}
	cookie := paired[0].Name + "=" + paired[0].Value

	for _, c := range []struct {
		name, remote, cookie string
		trusted, want        bool
	}{
		{"a trusted local program", here, "", true, true},
		{"an untrusted local program", here, "", false, false},
		{"an untrusted local program that paired", here, cookie, false, true},
		{"an unpaired LAN device", lan, "", false, false},
		{"a paired LAN device", lan, cookie, false, true},
	} {
		body := do(c.remote, "GET", "/app/", "", c.cookie, c.trusted).Body.String()
		if got := strings.Contains(body, `name="admiral-merge-token"`); got != c.want || !strings.Contains(body, "shell") {
			t.Errorf("%s: token in page = %v, want %v (%q)", c.name, got, c.want, body)
		}
	}
}

// A page loaded without the SameSite cookie has no token, so the app asks for it; no one gets it here who couldn't before.
func TestTheMergeTokenIsAnsweredOnlyToAKnownBrowser(t *testing.T) {
	a, err := auth.New(t.TempDir(), "7420")
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"app/index.html": {Data: []byte("<head></head>shell")}}
	mux := http.NewServeMux()
	a.Routes(mux)
	srv := &server.Server{UI: ui, Known: auth.KnownBrowser, Bearer: auth.BearerDevice, StationOf: func(r *http.Request) string { return r.Header.Get("Test-Station") }}
	mux.Handle("/", srv.Handler())
	h := a.Middleware(mux)
	do := func(remote, method, target, body string, hdr map[string]string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.RemoteAddr, r.Host = remote, "127.0.0.1:7420"
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r.WithContext(auth.WithCaller(r.Context(), auth.Known(trusted))))
		return rec
	}
	const lan, here = "192.168.1.20:5000", "127.0.0.1:5000"
	var minted struct{ Code string }
	if err := json.Unmarshal(do(here, "POST", "/api/pairing-codes", "", nil, true).Body.Bytes(), &minted); err != nil {
		t.Fatal(err)
	}
	paired := do(lan, "POST", "/api/v1/pair", `{"code":"`+minted.Code+`","cookie":true}`, nil, false).Result().Cookies()
	if len(paired) != 1 {
		t.Fatalf("pairing set cookies %v", paired)
	}
	cookie := map[string]string{"Cookie": paired[0].Name + "=" + paired[0].Value}
	page := do(lan, "GET", "/app/", "", nil, false).Body.String()
	if strings.Contains(page, "admiral-merge-token") {
		t.Fatalf("a page loaded without the cookie carries the token: %q", page)
	}
	inPage := regexp.MustCompile(`name="admiral-merge-token" content="([0-9a-f]+)"`).FindStringSubmatch(do(lan, "GET", "/app/", "", cookie, false).Body.String())
	if inPage == nil {
		t.Fatal("the paired page carries no token")
	}

	for _, c := range []struct {
		name, remote string
		hdr          map[string]string
		trusted      bool
		want         int
	}{
		{"a paired device", lan, cookie, false, 200},
		{"a trusted local program", here, nil, true, 200},
		{"an unpaired device", lan, nil, false, 401},
		{"an untrusted local program", here, nil, false, 401},
		{"a paired station", here, map[string]string{"Test-Station": "mini"}, true, 403},
		{"a bearer token", lan, map[string]string{"Authorization": "Bearer " + paired[0].Value}, false, 403},
		{"another site's page", here, map[string]string{"Origin": "https://example.test"}, true, 403},
	} {
		rec := do(c.remote, "GET", "/api/v1/merge-token", "", c.hdr, c.trusted)
		if rec.Code != c.want || strings.Contains(rec.Body.String(), inPage[1]) != (c.want == 200) {
			t.Errorf("%s: %d %q, want %d", c.name, rec.Code, rec.Body, c.want)
		}
		if cc, cors := rec.Header().Get("Cache-Control"), rec.Header().Get("Access-Control-Allow-Origin"); c.want == 200 && (cc != "no-store" || cors != "") {
			t.Errorf("%s: Cache-Control %q, Access-Control-Allow-Origin %q", c.name, cc, cors)
		}
	}
}
