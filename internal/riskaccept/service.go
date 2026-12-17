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

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
)

// Service is the risk acceptance API. An empty Platform is runtime.GOOS; a nil MergeGuard refuses every write.
type Service struct {
	Store      *Store
	Config     func() *config.Config
	Platform   string
	MergeGuard func(http.Handler) http.Handler
	// StationOf names the paired station a request comes from, or "".
	StationOf func(*http.Request) string
	// Accepted is told after an acceptance is written, so a held launch's Inbox item can close.
	Accepted func(fleet, harness, platform string)
	// LaunchHeld replays the launches held for the key and answers one result each; nil replays nothing.
	LaunchHeld func(ctx context.Context, fleet, harness, platform string) []HeldResult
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
	// Version is the harness version the fleet runs now; the list fills it.
	Version string `json:"version,omitempty"`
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
			version := s.Store.Version(r.Context(), f, h)
			for _, p := range platforms {
				st, err := s.Store.State(f.Key, h, p)
				if err != nil {
					log.Printf("admiral: risk acceptance: %v", err) // st reads as not accepted
				}
				entries = append(entries, entry{f.Key, h, p, version, st})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"platform": s.platform(), "entries": entries})
}

// A paired station applied its own merge guard before forwarding, so it passes; everyone else needs this page's.
// The guard is looked up per request, since main wires it after the routes are registered.
func (s *Service) guarded(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.MergeGuard == nil:
			writeError(w, http.StatusForbidden, "accepting and withdrawing risks is not available")
		case s.StationOf != nil && s.StationOf(r) != "":
			h(w, r)
		default:
			s.MergeGuard(h).ServeHTTP(w, r)
		}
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
		IDs        []string `json:"ids"`
		LaunchHeld bool     `json:"launch_held"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be JSON")
		return
	}
	st, err := s.Store.Accept(fleet.Key, harness, platform, req.IDs, s.Store.Version(r.Context(), fleet, harness))
	switch {
	case errors.Is(err, ErrIDs):
		writeError(w, http.StatusBadRequest, "ids must name every current risk and nothing off the list")
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		// The replay runs before Accepted closes the item, which keeps any launch that is refused again named on it.
		var held []HeldResult
		if req.LaunchHeld && s.LaunchHeld != nil {
			// A relay's timeout or a closed page must not cut the replay short.
			held = s.LaunchHeld(context.WithoutCancel(r.Context()), fleet.Key, harness, platform)
		}
		if s.Accepted != nil {
			s.Accepted(fleet.Key, harness, platform)
		}
		out := struct {
			entry
			Held []HeldResult `json:"held,omitempty"`
		}{entry{Fleet: fleet.Key, Harness: harness, Platform: platform, State: st}, held}
		if req.LaunchHeld && held == nil {
			out.Held = []HeldResult{}
		}
		writeJSON(w, http.StatusOK, out)
	}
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
	writeJSON(w, http.StatusOK, entry{Fleet: fleet.Key, Harness: harness, Platform: platform, State: st})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
