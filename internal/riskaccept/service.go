package riskaccept

import (
	"net/http"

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
	stub := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotImplemented) }
	mux.HandleFunc("GET /api/risk-acceptance", stub)
	mux.HandleFunc("POST /api/fleets/{key}/risk-acceptance/{harness}/{platform}", stub)
	mux.HandleFunc("DELETE /api/fleets/{key}/risk-acceptance/{harness}/{platform}", stub)
}

func (s *Service) Connected(*server.Client) {}

// State is the fleet's and harness's state on this station's platform, which a launch gate reads.
func (s *Service) State(fleet, harness string) (State, error) { return State{}, errNotBuilt }
