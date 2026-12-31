// Package auth decides who may reach Admiral (ADRs 0031 and 0032): a local request
// needs nothing, everyone else presents the token of a paired device or station.
package auth

import (
	"context"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"html"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
)

const cookieMaxAge = 400 * 24 * 60 * 60

type pathKind int

const (
	pathNone     pathKind = iota // a peer and headers that fit neither route in
	pathLocal                    // this computer, no proxy in between, asked by a program that may be trusted
	pathLAN                      // a LAN peer connecting directly
	pathTailnet                  // tailscale serve: a loopback peer carrying the user's login
	pathStranger                 // this computer, asked by a program that may not be trusted: it has to pair
)

type route struct {
	kind  pathKind
	login string
}

type ctxKey struct{}

type bearerKey struct{}

func classify(r *http.Request) route {
	loopback := peerIsLoopback(r)
	proxied := hasProxyHeaders(r)
	switch {
	case loopback && !proxied && hostAllowed(r.Host):
		// Asked last and only here: finding the caller costs a read of the machine's TCP table.
		if !trustedCaller(r.Context()) {
			return route{kind: pathStranger}
		}
		return route{kind: pathLocal}
	case loopback:
		// Decoded and trimmed here only, so the allowlist, the recorded login and the device binding agree.
		if login := strings.TrimSpace(decodeLogin(r.Header.Get("Tailscale-User-Login"))); login != "" {
			return route{kind: pathTailnet, login: login}
		}
	case !proxied:
		return route{kind: pathLAN}
	}
	return route{kind: pathNone}
}

// decodeLogin undoes the RFC 2047 encoding tailscale serve gives a login that isn't plain ASCII.
// It decodes only what Tailscale's encoder would produce, so an ASCII login that merely looks encoded stays as sent.
func decodeLogin(v string) string {
	if d, err := new(mime.WordDecoder).DecodeHeader(v); err == nil && mime.QEncoding.Encode("utf-8", d) == v {
		return d
	}
	return v
}

// route is classify plus the remote settings, read on every request so an edit applies at once:
// a tailnet request needs the mode on and its login on the allowlist.
func (a *Auth) route(r *http.Request) route {
	rt := classify(r)
	if rt.kind != pathTailnet {
		return rt
	}
	on, logins := a.remote()
	if on && slices.Contains(logins, rt.login) {
		return rt
	}
	return route{kind: pathNone}
}

// EnforceRemote ends every open tailnet socket the remote settings no longer allow: all of
// them with the mode off, else those whose login left the allowlist. Call it when the config changes.
func (a *Auth) EnforceRemote() {
	on, logins := a.remote()
	a.mu.Lock()
	defer a.mu.Unlock()
	for s := range a.socks {
		if s.disallowed(on, logins) {
			s.cancel()
		}
	}
}

// disallowed is whether these remote settings no longer allow the socket.
func (s *socket) disallowed(on bool, logins []string) bool {
	return s.login != "" && !(on && slices.Contains(logins, s.login))
}

// CutLAN ends every open socket that came in over the LAN, for when the listener stops serving it.
func (a *Auth) CutLAN() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for s := range a.socks {
		if s.kind == pathLAN {
			s.cancel()
		}
	}
}

// PathName is how the request reached Admiral: "local", "lan", "tailnet", or "" for none of those.
func PathName(r *http.Request) string {
	switch classify(r).kind {
	case pathLocal:
		return "local"
	case pathLAN:
		return "lan"
	case pathTailnet:
		return "tailnet"
	}
	return ""
}

// IsLocal reports whether the request comes from this computer itself: a loopback peer, no proxy headers,
// a Host that is one of this machine's own names, and on Windows a program that may be trusted.
func IsLocal(r *http.Request) bool { return classify(r).kind == pathLocal }

func hasProxyHeaders(r *http.Request) bool {
	for k := range r.Header {
		if k == "X-Forwarded-For" || k == "Forwarded" || strings.HasPrefix(k, "Tailscale-User-") {
			return true
		}
	}
	return false
}

func peerIsLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Browsers fetch the manifest link and the icons without credentials, so these static files open to any GET.
var installFiles = map[string]bool{
	"/manifest.webmanifest":        true,
	"/icons/icon-192.png":          true,
	"/icons/icon-512.png":          true,
	"/icons/icon-maskable-512.png": true,
	"/icons/apple-touch-icon.png":  true,
}

// staticShell reports whether the request fetches a file of the built new shell, which holds no data: the page for
// any /app/ route, one file under /assets/, and the worker.
func staticShell(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	// ServeMux routes on the escaped path, where %2F stays in one segment: only a plain, already-clean path means what it says.
	p := path.Clean(r.URL.Path)
	if r.URL.RawPath != "" || p != strings.TrimSuffix(r.URL.Path, "/") {
		return false
	}
	switch {
	case p == "/sw.js", p == "/app":
		return true
	case strings.HasPrefix(p, "/app/"):
		return path.Ext(p) == ""
	case strings.HasPrefix(p, "/assets/"):
		return path.Dir(p) == "/assets" && path.Ext(p) != ""
	}
	return false
}

// upgradesToWebSocket reads Upgrade as the WebSocket library does, as a list, so no upgrade goes untracked.
func upgradesToWebSocket(r *http.Request) bool {
	for _, v := range r.Header.Values("Upgrade") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "websocket") {
				return true
			}
		}
	}
	return false
}

// Only the ships socket and a ship's or crew boat's bridge socket, on a plain path: an encoded one could route
// elsewhere. A session starting "_" is a stand-in, a shell on this station rather than a ship; only a fleet's AdmiralBot has a path of its own.
func stationMayUpgrade(r *http.Request) bool {
	if r.URL.RawPath != "" {
		return false
	}
	if r.URL.Path == "/ws" || r.URL.Path == "/ws/v1" {
		return true
	}
	if fleet, ok := chatBridgeFleet(r.URL.Path); ok {
		return config.ValidFleetKey(fleet)
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/ws/v1/bridge/")
	if !ok {
		rest, ok = strings.CutPrefix(r.URL.Path, "/ws/bridge/")
	}
	parts := strings.Split(rest, "/")
	if slices.Contains(parts, ".") || slices.Contains(parts, "..") {
		return false
	}
	ship := ok && parts[0] != "" && !strings.HasPrefix(parts[0], "_")
	return ship && (len(parts) == 1 || len(parts) == 3 && parts[1] == "crew" && parts[2] != "")
}

// chatBridgeFleet is the key in a fleet's AdmiralBot bridge socket path, the one stand-in a station may open.
func chatBridgeFleet(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/ws/v1/chat/")
	if !ok {
		rest, ok = strings.CutPrefix(path, "/ws/chat/")
	}
	if !ok {
		return "", false
	}
	fleet, ok := strings.CutSuffix(rest, "/bridge")
	return fleet, ok
}

func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isWS := upgradesToWebSocket(r)
		r = pinCaller(r)
		// https too: behind a TLS proxy the page's origin is https.
		badOrigin := func() bool {
			origin := r.Header.Get("Origin")
			return origin != "" && (isWS || r.Method != http.MethodGet) &&
				!strings.EqualFold(origin, "http://"+r.Host) && !strings.EqualFold(origin, "https://"+r.Host)
		}

		if r.URL.Path == "/pair" || (r.URL.Path == "/api/v1/pair" && r.Method == http.MethodPost) {
			if badOrigin() {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			a.servePair(w, r, a.route(r))
			return
		}
		// Only the versioned path: the redeem is the one station route open without a token.
		if r.URL.Path == "/api/v1/stations/pair" && r.Method == http.MethodPost {
			if badOrigin() {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			a.serveStationPair(w, r)
			return
		}
		// Only the exact raw path: a cleaned "//" or "/." must still need a token. The redirect holds no data, so the
		// middleware answers it itself and nothing reaches the next handler.
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/" && r.URL.RawPath == "" {
			target := "/app/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.Method == http.MethodGet && installFiles[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		if staticShell(r) {
			next.ServeHTTP(w, a.identifyPage(r))
			return
		}
		rt := a.route(r)
		if rt.kind == pathLocal {
			if badOrigin() {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			a.touchThisMac()
			next.ServeHTTP(w, r)
			return
		}
		if rt.kind == pathNone {
			unauthorized(w, r)
			return
		}

		// Another station reads the version before it pairs. A token that is sent is still checked.
		if rt.kind == pathTailnet && r.Method == http.MethodGet && len(r.Header.Values("Authorization")) == 0 &&
			(r.URL.Path == "/api/version" || r.URL.Path == "/api/v1/version") {
			next.ServeHTTP(w, r)
			return
		}

		if token, ok := bearerToken(r); ok {
			id, ok := a.authenticate(token, rt)
			if !ok {
				if sid, ok := a.authenticateStation(r, token, rt); ok && (!isWS || stationMayUpgrade(r)) {
					r = r.WithContext(context.WithValue(r.Context(), stationKey{}, sid))
					if isWS {
						a.trackStation(w, r, next, token, sid, rt)
						return
					}
					next.ServeHTTP(w, r)
					return
				}
				if a.refuseGone(w, r, token, rt) {
					return
				}
				unauthorized(w, r)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), bearerKey{}, true))
			a.serve(w, r, next, isWS, id, rt)
			return
		}
		if c, err := r.Cookie(a.cookie); err == nil {
			if id, ok := a.authenticate(c.Value, rt); ok {
				if badOrigin() {
					http.Error(w, "forbidden origin", http.StatusForbidden)
					return
				}
				if a.shouldReissue(id) {
					a.setCookie(w, r, c.Value)
				}
				a.serve(w, r, next, isWS, id, rt)
				return
			}
		}
		unauthorized(w, r)
	})
}

// identifyPage names the device on a request for the shell's page, which is open to all, so KnownBrowser can answer.
func (a *Auth) identifyPage(r *http.Request) *http.Request {
	// Assets and the worker carry nothing that depends on who asks.
	if r.URL.Path != "/app" && !strings.HasPrefix(r.URL.Path, "/app/") {
		return r
	}
	if c, err := r.Cookie(a.cookie); err == nil {
		if id, ok := a.authenticate(c.Value, a.route(r)); ok {
			return r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
		}
	}
	return r
}

// KnownBrowser reports whether a page request comes from a trusted local program or a paired device.
func KnownBrowser(r *http.Request) bool {
	if _, ok := DeviceID(r); ok {
		return true
	}
	return IsLocal(r)
}

// DeviceID is the paired device that made the request; it is false on the Local route and for an unpaired caller.
func DeviceID(r *http.Request) (string, bool) {
	id, ok := r.Context().Value(ctxKey{}).(string)
	return id, ok && id != ""
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	return "", false
}

func (a *Auth) serve(w http.ResponseWriter, r *http.Request, next http.Handler, isWS bool, id string, rt route) {
	r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
	if isWS {
		a.track(w, r, next, id, rt)
		return
	}
	next.ServeHTTP(w, r)
}

// The bridge's sockets end too: their handlers read with the request's context,
// which is canceled when the device is revoked.
func (a *Auth) track(w http.ResponseWriter, r *http.Request, next http.Handler, id string, rt route) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	a.mu.Lock()
	if a.find(id) == nil { // revoked since it was checked
		a.mu.Unlock()
		unauthorized(w, r)
		return
	}
	a.serveTracked(w, r.WithContext(ctx), next, &socket{device: id, login: rt.login, kind: rt.kind, cancel: cancel})
}

func (a *Auth) trackStation(w http.ResponseWriter, r *http.Request, next http.Handler, token, id string, rt route) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	a.mu.Lock()
	// By token, not id: a pairing again since the check keeps the id.
	if a.findStationToken(token) == nil {
		a.mu.Unlock()
		unauthorized(w, r)
		return
	}
	a.serveTracked(w, r.WithContext(ctx), next, &socket{station: id, login: rt.login, kind: rt.kind, cancel: cancel})
}

// serveTracked is called with mu held, so nothing revokes between the check and the socket being listed.
func (a *Auth) serveTracked(w http.ResponseWriter, r *http.Request, next http.Handler, s *socket) {
	// Read again under mu: an EnforceRemote since the route was read could not see this socket.
	if s.login != "" && s.disallowed(a.remote()) {
		a.mu.Unlock()
		unauthorized(w, r)
		return
	}
	a.socks[s] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.socks, s)
		a.mu.Unlock()
	}()
	next.ServeHTTP(w, r)
}

func (a *Auth) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookie, Value: token, Path: "/", MaxAge: cookieMaxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

const unauthorizedPageFormat = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Admiral</title></head>
<body style="font-family: system-ui, sans-serif; margin: 3rem 1.5rem"><p>%s</p>
<p>%s, run <code>admiral pair</code> and open the address it prints, or <a href="/pair">enter the code</a>.</p></body></html>
`

func unauthorized(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}` + "\n"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	what, where := "This device isn't paired with Admiral.", "On "+computer.The(computer.GOOS())
	if isStranger(r) {
		what, where = strangerSays, strangerWhere
	}
	_, _ = w.Write([]byte(fmt.Sprintf(unauthorizedPageFormat, html.EscapeString(what), where)))
}

// hostAllowed guards loopback peers against DNS rebinding.
func hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return true
			}
		}
		return false
	}
	if name, err := os.Hostname(); err == nil {
		name = strings.ToLower(name)
		return host == name || host == strings.TrimSuffix(name, ".local")+".local"
	}
	return false
}

// BearerDevice reports whether the request authenticated with a paired device's bearer token, not a cookie.
func BearerDevice(r *http.Request) bool {
	b, _ := r.Context().Value(bearerKey{}).(bool)
	return b
}
