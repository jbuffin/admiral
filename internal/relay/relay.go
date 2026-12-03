// Package relay carries other stations' ships to this Admiral, and this Admiral's writes to theirs.
package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
)

// Stations is the paired stations and when they change; *auth.Auth is one.
type Stations interface {
	PairedStations() []auth.PairedStation
	OnStationsChanged(changed func())
}

var _ Stations = (*auth.Auth)(nil)

type Relay struct {
	// Self is this Admiral's station ID.
	Self     string
	Stations Stations
	// StationOf is the station making the request, empty for any other caller.
	StationOf func(*http.Request) string
	// Local serves this Admiral's own routes, for a write addressed to its own station ID.
	Local http.Handler
	// After is the reconnect delay; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Changed is called, with no lock held, when any station's ships change.
	Changed func()
	// MaxMessage and MaxShips cap what one station can make this Admiral hold; zero means the default.
	MaxMessage int64
	MaxShips   int
}

// Run keeps a subscription to every paired station until ctx ends.
func (r *Relay) Run(ctx context.Context) {}

// Ships is every connected station's latest ships, each as its station sent it.
func (r *Relay) Ships() []json.RawMessage { return nil }

func (r *Relay) Routes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/stations/{id}/ships/{session}/position", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":"not implemented"}` + "\n"))
	})
}

func (r *Relay) Connected(*server.Client) {}
