// Package server is Admiral's HTTP and WebSocket surface. Access control is in
// internal/auth and wraps the handler returned here.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/station"
)

func init() {
	// Go's built-in table has no woff2.
	_ = mime.AddExtensionType(".woff2", "font/woff2")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

type MessageHandler func(ctx context.Context, c *Client, raw json.RawMessage)

type Module interface {
	Routes(mux *http.ServeMux)
	// Connected runs after the client has registered with the hub.
	Connected(c *Client)
}

type Server struct {
	Version  string
	Commit   string
	UI       fs.FS
	Messages map[string]MessageHandler
	Config   *config.Manager
	Hub      *Hub
	// Path names how a request reached Admiral, for the move message; nil leaves every client's path unknown.
	Path func(*http.Request) string
	// Known is whether a page request's sender may hold the merge token; nil means none may.
	Known func(*http.Request) bool
	// Bearer is whether a request authenticated with a bearer token; nil means none did.
	Bearer func(*http.Request) bool
	// Device is the paired device id behind a request, empty when none; nil means none.
	Device func(*http.Request) string
	// StationOf is the paired station behind a request, empty when none; nil means none.
	StationOf func(*http.Request) string
	Modules   []Module
	// Capabilities entries are only ever added within v1; they are not harness
	// capabilities.
	Capabilities []string
	Station      func() station.Identity

	mergeTokenOnce sync.Once
	mergeToken     string
}

// MergeRefusedMessage is the error a merge guard answers, which a calling station matches.
const MergeRefusedMessage = "merging needs the shell's merge token"

// MergeTokenHeader carries the merge token the shell's page reads from its <meta name="admiral-merge-token">.
const MergeTokenHeader = "X-Admiral-Merge-Token"

// token is made once per process, so one from an earlier server never matches.
func (s *Server) token() string {
	s.mergeTokenOnce.Do(func() {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		s.mergeToken = hex.EncodeToString(b)
	})
	return s.mergeToken
}

// MergeGuard wraps the merge handler where it is registered, so the route is matched once. It sits inside the auth
// middleware: the token is on top of it, on every path, so a local curl is refused too.
func (s *Server) MergeGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The auth middleware skips its origin check for a bearer token; the merge route does not.
		if foreignOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get(MergeTokenHeader)), []byte(s.token())) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"` + MergeRefusedMessage + `"}` + "\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func foreignOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin != "" && !strings.EqualFold(origin, "http://"+r.Host) && !strings.EqualFold(origin, "https://"+r.Host)
}

// serveMergeToken gives the token to a page that was served without it: a cross-site navigation sends no cookie.
// A station and a bearer token pass KnownBrowser but never get the page, so they are refused by name.
func (s *Server) serveMergeToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	station := s.StationOf != nil && s.StationOf(r) != ""
	bearer := s.Bearer != nil && s.Bearer(r)
	if foreignOrigin(r) || station || bearer || s.Known == nil || !s.Known(r) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"` + MergeRefusedMessage + `"}` + "\n"))
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"token": s.token()})
}

var APIVersions = []int{1}

// OfflineStation is what a browser is told about a station that is offline.
type OfflineStation struct {
	Seen   time.Time `json:"seen,omitzero"`
	Reason string    `json:"reason,omitempty"`
}

// OtherVersionReason is why a station serving theirs cannot be used by one serving ours, empty when they share an API
// version. It names the older of the two.
func OtherVersionReason(ours, theirs []int, ourName, theirName string) string {
	if slices.ContainsFunc(theirs, func(n int) bool { return slices.Contains(ours, n) }) {
		return ""
	}
	older := ourName
	if len(theirs) == 0 || slices.Max(theirs) < slices.Max(ours) {
		older = theirName
	}
	return "on a different API version · update " + older
}

// Handler has no access control. The v1 prefix is stripped before routing, so
// every current and future route has a v1 path.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.serveWS)
	mux.HandleFunc("GET /api/config", s.serveConfig)
	mux.HandleFunc("PUT /api/default-fleet", s.serveDefaultFleetSave)
	mux.HandleFunc("GET /api/ships-settings", s.serveShipsSettings)
	mux.HandleFunc("PUT /api/ships-settings", s.serveShipsSettingsSave)
	mux.HandleFunc("PUT /api/fleets/{key}", s.serveFleetSave)
	mux.HandleFunc("GET /api/fleets/{key}/drafting", s.serveDraftingGet)
	mux.HandleFunc("PUT /api/fleets/{key}/drafting", s.serveDraftingPut)
	mux.HandleFunc("GET /api/version", s.serveVersion)
	mux.HandleFunc("GET /api/merge-token", s.serveMergeToken)
	mux.HandleFunc("GET /api/logos/{harness}", serveLogo)
	for _, m := range s.Modules {
		m.Routes(mux)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}` + "\n"))
	})
	mux.HandleFunc("/", s.serveUI)
	return stripV1(mux)
}

// versionedKey marks a request whose path carried the version stripV1 removed.
type versionedKey struct{}

func stripV1(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, root := range []string{"/api", "/ws"} {
			rest, ok := strings.CutPrefix(r.URL.Path, root+"/v1")
			if !ok || (rest != "" && rest[0] != '/') {
				continue
			}
			r2 := new(http.Request)
			*r2 = *r
			u := *r.URL
			u.Path = root + rest
			// Like http.StripPrefix: an encoded %2F in a path value must stay encoded.
			if u.RawPath != "" {
				if raw, ok := strings.CutPrefix(u.RawPath, root+"/v1"); ok {
					u.RawPath = root + raw
				} else {
					u.RawPath = ""
				}
			}
			r2.URL = &u
			r = r2.WithContext(context.WithValue(r2.Context(), versionedKey{}, true))
			break
		}
		next.ServeHTTP(w, r)
	})
}

// station is this Mac's identity as it is now; a server built without one answers an empty one.
func (s *Server) station() station.Identity {
	if s.Station == nil {
		return station.Identity{}
	}
	return s.Station()
}

func (s *Server) serveVersion(w http.ResponseWriter, r *http.Request) {
	caps := s.Capabilities
	if caps == nil {
		caps = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"version": s.Version, "commit": s.Commit, "api_versions": APIVersions, "capabilities": caps,
		"station": s.station(), "platform": runtime.GOOS,
	})
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has already answered
	}
	defer conn.CloseNow()
	ctx := r.Context()

	hello, _ := json.Marshal(map[string]string{"type": "hello", "version": s.Version, "commit": s.Commit})
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = conn.Write(wctx, websocket.MessageText, hello)
	cancel()
	if err != nil {
		return
	}

	path := ""
	if s.Path != nil {
		path = s.Path(r)
	}
	device := ""
	if s.Device != nil {
		device = s.Device(r)
	}
	versioned, _ := ctx.Value(versionedKey{}).(bool)
	station := ""
	if s.StationOf != nil {
		station = s.StationOf(r)
	}
	c := s.Hub.add(ctx, conn, path, s.Bearer != nil && s.Bearer(r), device, station, versioned)
	defer s.Hub.remove(c)
	s.sendConfig(c)
	if station != "" {
		s.Hub.tellWatching(c)
	}
	for _, m := range s.Modules {
		m.Connected(c)
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		// A station follows conversations and fleets and nothing more: nothing else it says counts as a window or reaches a module.
		if station != "" && !slices.Contains([]string{"conversation_open", "conversation_close", "fleet_open", "fleet_close"}, msg.Type) {
			continue
		}
		if msg.Type == "presence" {
			s.handlePresence(c, data)
			continue
		}
		if h := s.Messages[msg.Type]; h != nil {
			h(ctx, c, data)
		}
	}
}

// handlePresence takes idle_ms rather than a timestamp, so the window's clock cannot skew the answer.
func (s *Server) handlePresence(c *Client, data []byte) {
	var p struct {
		Visible bool `json:"visible"`
		IdleMS  int  `json:"idle_ms"`
	}
	if json.Unmarshal(data, &p) != nil || p.IdleMS < 0 {
		return
	}
	// Anything past the window is idle already; the clamp keeps the Duration from overflowing.
	c.setPresence(p.Visible, time.Duration(min(p.IdleMS, int(WatchWindow.Milliseconds())+1000))*time.Millisecond, s.Hub.Now())
	s.Hub.tellStations()
}

func (s *Server) sendConfig(c *Client) {
	if s.Config != nil {
		_ = c.SendOnce("config", func() any { return s.Config.View() })
	}
}

func (s *Server) WatchConfig(ctx context.Context) {
	if s.Config == nil {
		return
	}
	changes, unsubscribe := s.Config.Subscribe()
	defer unsubscribe()
	for {
		select {
		case <-changes:
			s.Hub.BroadcastOnce("config", func() any { return s.Config.View() })
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) serveConfig(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(s.Config.View())
}

// serveFleetSave takes the fields in the body and ignores every other key, so docks, env and name stay as stored.
func (s *Server) serveFleetSave(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		SearchRoots   *[]string `json:"search_roots"`
		Owners        *[]string `json:"owners"`
		WakeReviewers *[]string `json:"wake_reviewers"`
		CloneRoot     *string   `json:"clone_root"`
		Color         *string   `json:"color"`
		Notify        *bool     `json:"notify"`
		// Each key is checked on save, so a misspelled one is refused.
		CrewSharing map[string]json.RawMessage `json:"crew_sharing"`
		Chat        map[string]json.RawMessage `json:"chat"`
		Preset      *string                    `json:"preset"`
		// Each Limit key is checked on save too.
		Limits map[string]json.RawMessage `json:"limits"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	err := s.Config.SetFleetFields(r.PathValue("key"), config.FleetFields{
		SearchRoots: req.SearchRoots, Owners: req.Owners, WakeReviewers: req.WakeReviewers, CloneRoot: req.CloneRoot, Color: req.Color, Notify: req.Notify, CrewSharing: req.CrewSharing, Chat: req.Chat, Preset: req.Preset, Limits: req.Limits})
	switch {
	case errors.Is(err, config.ErrNoFleet):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, config.ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(s.Config.View())
	}
}

func (s *Server) serveDefaultFleetSave(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Fleet string `json:"fleet"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "request is not valid JSON with a fleet key: "+err.Error())
		return
	}
	if req.Fleet == "" {
		writeJSONError(w, http.StatusBadRequest, "fleet is required")
		return
	}
	err := s.Config.SetDefaultFleet(req.Fleet)
	switch {
	case errors.Is(err, config.ErrNoFleet):
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, config.ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(s.Config.View())
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// Only the harness names Admiral knows are looked up, so the path never takes
// anything the request wrote.
func serveLogo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("harness")
	if !slices.Contains(config.Harnesses(), name) {
		http.NotFound(w, r)
		return
	}
	dir, err := home.Resolve()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "logos", name+".svg"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (s *Server) serveUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		// Temporary, not permanent: a cached 301 would outlive a rollback.
		target := "/app/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", target) // no body: an unpaired device may see this answer
		w.WriteHeader(http.StatusFound)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(s.UI, name)
	if err != nil && path.Ext(name) == "" {
		switch {
		case r.URL.Path == "/app" || strings.HasPrefix(r.URL.Path, "/app/"):
			name = "app/index.html" // the new shell's own routes
		case r.URL.Path == "/classic" || strings.HasPrefix(r.URL.Path, "/classic/"):
			name = "index.html" // the frozen old UI
		default:
			http.NotFound(w, r)
			return
		}
		data, err = fs.ReadFile(s.UI, name)
	}
	if err != nil {
		if path.Base(name) == "index.html" {
			http.Error(w, "UI not built: run make build", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if name == "app/index.html" {
		meta := ""
		// The page is open to all, and the token lets its holder merge.
		if s.Known != nil && s.Known(r) {
			meta = `<meta name="admiral-merge-token" content="` + s.token() + `">`
		}
		// A cached shell compares this stamp with /api/version to notice a server it no longer matches.
		meta += fmt.Sprintf(`<meta name="admiral-build" content="%s %s">`, html.EscapeString(s.Version), html.EscapeString(s.Commit))
		data = bytes.Replace(data, []byte("</head>"), []byte(meta+"</head>"), 1)
	}
	http.ServeContent(w, r, name, time.Time{}, bytesReader(data))
}
