package ships

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// HostReport serves GET /api/session-host and the `session_host` message with the same body, for a session host reached over a pipe.
type HostReport struct {
	Ships *Service
	Hub   *server.Hub
}

type hostReport struct {
	sessionhost.HostStatus
	// Ships is how many a restart of the host would end.
	Ships int `json:"ships"`
}

func (h *HostReport) body() map[string]any {
	status, _, _ := sessionhost.StatusOf(h.Ships.Host)
	return map[string]any{"type": "session_host", "host": hostReport{status, h.Ships.runningShips()}}
}

// runningShips counts launch records, as an outdated host cannot be asked what it runs.
func (s *Service) runningShips() (n int) {
	for _, r := range s.launchRecords() {
		if _, moored := s.mooredRecord(r.Session); !moored && r.LostAt.IsZero() && !r.Ended {
			n++
		}
	}
	return n
}

// Run pushes each change of the host's state until ctx ends.
func (h *HostReport) Run(ctx context.Context) {
	for {
		_, changed, ok := sessionhost.StatusOf(h.Ships.Host)
		if !ok {
			return
		}
		h.Broadcast()
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

func (h *HostReport) Broadcast() { h.Hub.BroadcastOnce("session_host", func() any { return h.body() }) }

func (h *HostReport) Connected(c *server.Client) {
	_ = c.SendOnce("session_host", func() any { return h.body() })
}

func (h *HostReport) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/session-host", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.body())
	})
}
