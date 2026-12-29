package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// HostReport serves GET /api/session-host and the `session_host` message with the same body.
type HostReport struct {
	Ships *Service
	Hub   *server.Hub
	// Restart ends the host and everything in it, and starts none.
	Restart func(context.Context) error
	// Guard asks for the page's token; nil refuses the restart.
	Guard func(http.Handler) http.Handler
	// StationOf names the paired station a request is from; one that read the page's token would pass Guard.
	StationOf func(*http.Request) string
	// restarting makes the check that the host is outdated and its end one step.
	restarting sync.Mutex
}

type hostReport struct {
	sessionhost.HostStatus
	// Ships is how many a restart of the host would end.
	Ships int `json:"ships"`
}

// stalledReport adds the tmux servers that have stopped answering, without their sockets' paths.
type stalledReport struct {
	hostReport
	NotAnswering []unansweredServer `json:"not_answering"`
}

type unansweredServer struct {
	Fleet string `json:"fleet,omitempty"` // none for the Station tmux server
	Ships int    `json:"ships"`
}

func (h *HostReport) body() map[string]any {
	status, _, _ := sessionhost.StatusOf(h.Ships.Host)
	running := h.Ships.runningShips()
	var stalled []unansweredServer
	for _, u := range sessionhost.NotAnsweringOf(h.Ships.Host) {
		server := unansweredServer{Fleet: u.Fleet}
		for _, r := range running {
			if r.Socket == u.Socket || (r.Socket == "" && u.Fleet == "") {
				server.Ships++
			}
		}
		stalled = append(stalled, server)
	}
	var host any = hostReport{status, len(running)}
	if stalled != nil {
		host = stalledReport{hostReport{status, len(running)}, stalled}
	}
	return map[string]any{"type": "session_host", "host": host}
}

// runningShips is by launch record, as an outdated or stalled host cannot be asked what it runs.
func (s *Service) runningShips() (running []moor.LaunchRecord) {
	for _, r := range s.launchRecords() {
		if _, moored := s.mooredRecord(r.Session); !moored && r.LostAt.IsZero() && !r.Ended {
			running = append(running, r)
		}
	}
	return running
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
	mux.Handle("POST /api/session-host/restart", h.guarded(h.restart))
}

func (h *HostReport) guarded(next http.HandlerFunc) http.Handler {
	if h.Guard == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			refuse(w, http.StatusForbidden, server.MergeRefusedMessage)
		})
	}
	guarded := h.Guard(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.StationOf != nil && h.StationOf(r) != "" {
			refuse(w, http.StatusForbidden, "another station cannot restart this station's session host")
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

const unreachedHelp = "Admiral cannot reach the session host to end it. End the admiral-*.exe process in Task Manager, then try again."

// restart ends an outdated host, and answers once it has gone.
func (h *HostReport) restart(w http.ResponseWriter, r *http.Request) {
	h.restarting.Lock()
	defer h.restarting.Unlock()
	// A page that hangs up does not stop a restart half way.
	ctx := context.WithoutCancel(r.Context())
	if !errors.Is(sessionhost.Outdated(ctx, h.Ships.Host), sessionhost.ErrHostOutdated) || h.Restart == nil {
		refuse(w, http.StatusConflict, "The session host is not from an older version, so there is nothing to restart.")
		return
	}
	switch err := h.Restart(ctx); {
	case errors.Is(err, sessionhost.ErrHostUnreached):
		refuse(w, http.StatusInternalServerError, unreachedHelp)
	case err != nil:
		refuse(w, http.StatusInternalServerError, "Admiral could not restart the session host: "+err.Error())
	default:
		// Looked at again at once, so that the pushed state does not trail the answer.
		_ = sessionhost.Outdated(ctx, h.Ships.Host)
		w.WriteHeader(http.StatusNoContent)
	}
}

func refuse(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
