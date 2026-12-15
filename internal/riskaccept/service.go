package riskaccept

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"runtime"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
)

// Service is the risk acceptance API. An empty Platform is runtime.GOOS; a nil MergeGuard refuses every write.
type Service struct {
	Store      *Store
	Config     func() *config.Config
	Platform   string
	MergeGuard func(http.Handler) http.Handler
	// StationOf names the paired station a request comes from, or ""; a station is never let past the guard.
	StationOf func(*http.Request) string
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/risk-acceptance", s.list)
	mux.Handle("POST /api/fleets/{key}/risk-acceptance/{harness}/{platform}", s.guarded(s.accept))
	mux.Handle("DELETE /api/fleets/{key}/risk-acceptance/{harness}/{platform}", s.guarded(s.withdraw))
}

func (s *Service) Connected(*server.Client) {}

// State is the fleet's and harness's state on this station's platform, which a launch gate reads.
func (s *Service) State(fleet, harness string) (State, error) {
	return s.Store.State(fleet, harness, s.platform())
}

func (s *Service) platform() string { return cmp.Or(s.Platform, runtime.GOOS) }

type entry struct {
	Fleet    string `json:"fleet"`
	Harness  string `json:"harness"`
	Platform string `json:"platform"`
	State
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	only := r.URL.Query().Get("fleet")
	fleets := s.Config().Fleets
	if only != "" {
		f, ok := s.Config().Fleet(only)
		if !ok {
			writeError(w, http.StatusNotFound, "no such fleet")
			return
		}
		fleets = []config.Fleet{f}
	}
	entries := []entry{}
	for _, f := range fleets {
		for _, h := range harnesses {
			for _, p := range platforms {
				st, err := s.Store.State(f.Key, h, p)
				if err != nil {
					log.Printf("admiral: risk acceptance: %v", err) // st reads as not accepted
				}
				entries = append(entries, entry{f.Key, h, p, st})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"platform": s.platform(), "entries": entries})
}

// guarded lets only the engineer's own page write. It looks the guard up per request, since main wires it after
// the routes are registered, and a paired station never passes: each station's record is made on that station.
func (s *Service) guarded(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.MergeGuard == nil || s.StationOf != nil && s.StationOf(r) != "" {
			writeError(w, http.StatusForbidden, "risks are accepted and withdrawn only in this Admiral's own page")
			return
		}
		s.MergeGuard(h).ServeHTTP(w, r)
	})
}

// target answers a request that names no record this station may write.
func (s *Service) target(w http.ResponseWriter, r *http.Request) (fleet config.Fleet, harness, platform string, ok bool) {
	harness, platform = r.PathValue("harness"), r.PathValue("platform")
	fleet, known := s.Config().Fleet(r.PathValue("key"))
	switch {
	case !known:
		writeError(w, http.StatusNotFound, "no such fleet")
	case !slices.Contains(harnesses, harness) || !slices.Contains(platforms, platform):
		writeError(w, http.StatusNotFound, "that harness and platform have no risk list")
	case platform != s.platform():
		writeError(w, http.StatusConflict, "risks for "+platformNames[platform]+" are accepted and withdrawn on a "+platformNames[platform]+" station")
	default:
		ok = true
	}
	return fleet, harness, platform, ok
}

func (s *Service) accept(w http.ResponseWriter, r *http.Request) {
	fleet, harness, platform, ok := s.target(w, r)
	if !ok {
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be JSON")
		return
	}
	st, err := s.Store.Accept(fleet.Key, harness, platform, req.IDs, s.version(r.Context(), fleet, harness))
	switch {
	case errors.Is(err, ErrIDs):
		writeError(w, http.StatusBadRequest, "ids must name every current risk and nothing off the list")
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, entry{fleet.Key, harness, platform, st})
	}
}

// versionTimeout bounds asking a harness for its version while the engineer waits.
const versionTimeout = 10 * time.Second

// version is what the record keeps, "" when the harness's version can't be told.
func (s *Service) version(ctx context.Context, fleet config.Fleet, harness string) string {
	if harness == "copilot" {
		if v := s.Store.copilotVersion(fleet.Key); v != "" {
			return v
		}
	}
	line, _, _ := capabilities.Open(s.Store.Home).Version(fleet.Key, harness)
	if line == "" {
		line, _ = capabilities.DetectVersion(ctx, fleet, harness, versionTimeout)
	}
	return Semver(line)
}

func (s *Service) withdraw(w http.ResponseWriter, r *http.Request) {
	fleet, harness, platform, ok := s.target(w, r)
	if !ok {
		return
	}
	if err := s.Store.Withdraw(fleet.Key, harness, platform); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	st, err := s.Store.State(fleet.Key, harness, platform)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry{fleet.Key, harness, platform, st})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
