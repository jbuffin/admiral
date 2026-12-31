package relay

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/jbuffin/admiral/internal/auth"
)

// How current the ships a removal count was made from are.
const (
	knownLive = "live"
	knownLast = "last_known"
	knownNone = "none"
)

// The ship status a count sets apart, spelled out because the ships tests import this package.
const statusMoored = "moored"

type removalCount struct {
	Name           string `json:"name"`
	Ships          int    `json:"ships"`
	Moored         int    `json:"moored"`
	KeepsRunningOn string `json:"keeps_running_on"`
	Known          string `json:"known"`
}

// serveRemovalCount says what removing a station, or leaving when the id is this one's, would take off the screen.
func (r *Relay) serveRemovalCount(w http.ResponseWriter, req *http.Request) {
	if r.refuseStationCaller(w, req, "only a person can ask what a removal would take") {
		return
	}
	id := req.PathValue("id")
	stations := r.Stations.PairedStations()
	leaving := id == r.Self
	if !leaving {
		i := slices.IndexFunc(stations, func(s auth.PairedStation) bool { return s.ID == id })
		if i < 0 {
			writeError(w, http.StatusNotFound, "no such station")
			return
		}
		stations = stations[i : i+1]
	}
	var c removalCount
	switch {
	case !leaving:
		c.Name, c.KeepsRunningOn = stations[0].Name, stations[0].Name
	case r.SelfName != nil:
		c.Name = r.SelfName()
	}
	var live, last int
	for _, s := range stations {
		list, known := r.knownShips(s.ID)
		switch known {
		case knownLive:
			live++
		case knownLast:
			last++
		}
		for _, raw := range list {
			var sh struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(raw, &sh) != nil {
				continue
			}
			c.Ships++
			if sh.Status == statusMoored {
				c.Moored++
			}
		}
	}
	switch {
	case live == len(stations):
		c.Known = knownLive
	case live+last > 0:
		c.Known = knownLast
	default:
		c.Known = knownNone
	}
	writeJSON(w, http.StatusOK, c)
}

// knownShips is a station's ships as listed now, or as it last listed them.
func (r *Relay) knownShips(station string) ([]json.RawMessage, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f != nil && f.listed {
		return slices.Clone(f.ships), knownLive
	}
	if st, ok := r.stored[station]; ok {
		return slices.Clone(st.Ships), knownLast
	}
	if f != nil && len(f.ships) > 0 {
		return slices.Clone(f.ships), knownLast
	}
	return nil, knownNone
}
