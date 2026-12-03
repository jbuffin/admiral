package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// ApplyChange applies a change a station sent; an error leaves it to be sent again.
type ApplyChange func(ctx context.Context, from string, payload json.RawMessage) error

// WithBackoff sets the first wait before an offline station is tried again, and the longest.
func WithBackoff(first, longest time.Duration) Option { return func(*Auth) {} }

// HandleChange registers what applies changes of a kind.
func (a *Auth) HandleChange(kind string, apply ApplyChange) {}

// SendChange queues a change for one station.
func (a *Auth) SendChange(stationID, kind string, payload any) error { return nil }

// Spread queues a change for every station.
func (a *Auth) Spread(kind string, payload any) error { return nil }

// DeliverDue makes one pass over the queues that are due and returns when its attempts have ended.
func (a *Auth) DeliverDue(ctx context.Context) {}

// RunSpreader delivers queued changes until ctx ends.
func (a *Auth) RunSpreader(ctx context.Context) {}

func (a *Auth) serveStationChange(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "not implemented"})
}
