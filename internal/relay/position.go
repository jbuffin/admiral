package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
)

const (
	forwardTimeout = 20 * time.Second
	maxPosition    = 4096
	maxAnswer      = 64 << 10
)

func (r *Relay) Routes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/stations/{id}/ships/{session}/position", r.servePosition)
}

// servePosition saves a ship's open water position on the station that owns the ship.
func (r *Relay) servePosition(w http.ResponseWriter, req *http.Request) {
	if r.StationOf != nil && r.StationOf(req) != "" {
		writeError(w, http.StatusForbidden, "a station can't write through another station")
		return
	}
	id, session := req.PathValue("id"), req.PathValue("session")
	// "." and ".." survive escaping and would name another route.
	if session == "." || session == ".." {
		writeError(w, http.StatusNotFound, "ship not found")
		return
	}
	path, raw := "/ships/"+session+"/position", "/ships/"+url.PathEscape(session)+"/position"
	if id == r.Self {
		if r.Local == nil {
			writeError(w, http.StatusServiceUnavailable, "this station can't save positions yet")
			return
		}
		own := req.Clone(req.Context())
		own.URL.Path, own.URL.RawPath = "/api"+path, "/api"+raw
		r.Local.ServeHTTP(w, own)
		return
	}
	var station *auth.PairedStation
	for _, s := range r.Stations.PairedStations() {
		if s.ID == id {
			station = &s
		}
	}
	if station == nil {
		writeError(w, http.StatusNotFound, "no such station")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxPosition))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "position could not be read: "+err.Error())
		return
	}
	r.forward(w, req.Context(), *station, "/api/v1"+raw, body)
}

func (r *Relay) forward(w http.ResponseWriter, ctx context.Context, station auth.PairedStation, path string, body []byte) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = forwardTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fail := func(err error) {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, station.Name+" did not answer in time")
			return
		}
		writeError(w, http.StatusBadGateway, station.Name+" is offline")
	}
	out, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimSuffix(station.URL, "/")+path, bytes.NewReader(body))
	if err != nil {
		fail(err)
		return
	}
	out.Header.Set("Content-Type", "application/json")
	out.Header.Set("Authorization", "Bearer "+station.Token)
	resp, err := stationClient.Do(out)
	if err != nil {
		fail(err)
		return
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		fail(err)
		return
	}
	// A 401 passed on would tell the browser it is signed out of this Admiral.
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		writeError(w, http.StatusBadGateway, station.Name+" refused this Admiral's token")
		return
	}
	// Never the station's content type: its answer is served from this Admiral's origin.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
