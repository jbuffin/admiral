package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/jbuffin/admiral/internal/stationload"
	"github.com/jbuffin/admiral/internal/tailscale"
)

// serveStationLoad relays a paired station's load figures.
func (a *Auth) serveStationLoad(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var s stationRecord
	a.mu.Lock()
	old := a.station(id)
	callable := a.callable(id)
	if old != nil {
		s = *old
	}
	a.mu.Unlock()
	switch {
	case old == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such station"})
		return
	case !callable:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the station has not sent its token yet"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.statusWait)
	defer cancel()
	load, err := a.askLoad(ctx, s.NodeName, s.PeerToken)
	switch {
	case errors.Is(err, errNoLoad):
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": err.Error(), "missing": []string{capLoad}})
	case errors.As(err, new(*tailscale.LookupError)):
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the station did not give its load"})
	default:
		writeJSON(w, http.StatusOK, load)
	}
}

var errNoLoad = errors.New("the station gives no load; update it")

func (a *Auth) askLoad(ctx context.Context, dns, token string) (stationload.Load, error) {
	v, err := a.askVersion(ctx, dns, token)
	if err != nil {
		return stationload.Load{}, err
	}
	if !slices.Contains(v.Capabilities, capLoad) {
		return stationload.Load{}, errNoLoad
	}
	// Field by field, so one value that can't be held costs only itself.
	var sent map[string]json.RawMessage
	if err := a.getStation(ctx, dns, token, "/api/v1/station/load", &sent); err != nil {
		return stationload.Load{}, err
	}
	return readLoad(sent), nil
}

// The other station chooses all of this, so what it cannot mean is dropped.
func readLoad(sent map[string]json.RawMessage) stationload.Load {
	number := func(key string, low, high float64) *float64 {
		var n *float64
		if json.Unmarshal(sent[key], &n) != nil || n == nil || *n < low || *n > high {
			return nil
		}
		return n
	}
	l := stationload.Load{CPUPercent: number("cpuPercent", 0, 100), RAMPercent: number("ramPercent", 0, 100), SSDPercent: number("ssdPercent", 0, 100)}
	var level int
	if json.Unmarshal(sent["memoryPressure"], &level) == nil && (level == 1 || level == 2 || level == 4) {
		l.MemoryPressure = &level
	}
	var avg []float64
	if json.Unmarshal(sent["load"], &avg) == nil && len(avg) == 3 && slices.Min(avg) >= 0 && slices.Max(avg) <= 10000 {
		l.Load = avg
	}
	var cores int
	if json.Unmarshal(sent["cores"], &cores) == nil && cores >= 1 && cores <= 4096 {
		l.Cores = cores
	}
	return l
}
