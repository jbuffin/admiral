package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

const (
	// The largest body an owning route reads.
	maxFleetBody = 1 << 20
	// A campaign carries its whole issue tree, and a row or pull request its full text.
	maxTree = 8 << 20
)

// The fleet routes another station answers, as it names them after /api/; add a route here and to docs/api.md.
var fleetRoutes = []stationRoute{
	{method: http.MethodGet, name: "chat/{fleet}/session", maxAnswer: maxPage},
	{method: http.MethodGet, name: "chat/{fleet}/commitments"},
	{method: http.MethodGet, name: "chat/{fleet}/notes"},
	{method: http.MethodGet, name: "chat/{fleet}/instructions"},
	{method: http.MethodPost, name: "chat/{fleet}/messages"},
	{method: http.MethodPost, name: "chat/{fleet}/interrupt"},
	{method: http.MethodPost, name: "chat/{fleet}/new", slow: true},
	{method: http.MethodPost, name: "chat/{fleet}/restart"},
	{method: http.MethodPost, name: "chat/{fleet}/start", slow: true},
	{method: http.MethodPost, name: "chat/{fleet}/questions/{id}/answer"},
	{method: http.MethodPost, name: "chat/{fleet}/need-cards/{card}/answer", slow: true},
	{method: http.MethodPost, name: "chat/{fleet}/notes/{id}/promote"},
	{method: http.MethodDelete, name: "chat/{fleet}/commitments/{id}"},
	{method: http.MethodDelete, name: "chat/{fleet}/notes/{id}"},
	{method: http.MethodPut, name: "chat/{fleet}/instructions"},

	{method: http.MethodGet, name: "fleets/{key}/routines"},
	{method: http.MethodPost, name: "fleets/{key}/routines"},
	{method: http.MethodPost, name: "fleets/{key}/routines/draft", slow: true},
	{method: http.MethodPut, name: "fleets/{key}/routines/{id}"},
	{method: http.MethodDelete, name: "fleets/{key}/routines/{id}"},
	{method: http.MethodPost, name: "fleets/{key}/routines/{id}/on"},
	{method: http.MethodPost, name: "fleets/{key}/routines/{id}/off"},
	{method: http.MethodPost, name: "fleets/{key}/routines/{id}/mute"},
	{method: http.MethodGet, name: "fleets/{key}/routines/{id}/runs"},
	{method: http.MethodGet, name: "fleets/{key}/routines/{id}/runs/{trigger}"},
	{method: http.MethodPost, name: "fleets/{key}/routines/{id}/runs/{trigger}/promote", slow: true},
	{method: http.MethodPost, name: "fleets/{key}/routines/{id}/runs/{trigger}/undo", slow: true},
	{method: http.MethodGet, name: "fleets/{key}/routine-drafts/{id}"},

	{method: http.MethodGet, name: "fleets/{key}/hold-fire"},
	{method: http.MethodPost, name: "fleets/{key}/hold-fire/on"},
	{method: http.MethodPost, name: "fleets/{key}/hold-fire/off"},

	{method: http.MethodGet, name: "fleets/{key}/standing-orders"},
	{method: http.MethodPut, name: "fleets/{key}/standing-orders"},
	{method: http.MethodPost, name: "fleets/{key}/standing-orders/draft", slow: true},
	{method: http.MethodPost, name: "fleets/{key}/standing-orders/copy"},

	{method: http.MethodGet, name: "campaigns", maxAnswer: maxTree},
	{method: http.MethodGet, name: "campaigns/{id}", maxAnswer: maxTree, slow: true},
	{method: http.MethodPost, name: "campaigns", maxAnswer: maxTree, slow: true},
	{method: http.MethodPost, name: "campaigns/create", maxAnswer: maxTree, slow: true},
	{method: http.MethodPost, name: "campaigns/{id}/launch", slow: true},
	{method: http.MethodPost, name: "campaigns/{id}/unfollow", maxAnswer: maxTree},
	{method: http.MethodPut, name: "campaigns/{id}/max-ships", maxAnswer: maxTree},
	{method: http.MethodPut, name: "campaigns/{id}/override", maxAnswer: maxTree},
	{method: http.MethodPut, name: "campaigns/{id}/work-repo", maxAnswer: maxTree},
	{method: http.MethodGet, name: "fleets/{key}/campaigns/search", slow: true},
	{method: http.MethodPost, name: "fleets/{key}/campaigns/draft", slow: true},

	{method: http.MethodGet, name: "sources"},
	{method: http.MethodGet, name: "sources/{key}/page", maxAnswer: maxPage},
	{method: http.MethodGet, name: "sources/{key}/schema"},
	{method: http.MethodGet, name: "sources/{key}/repos"},
	{method: http.MethodGet, name: "sources/{key}/pr", maxAnswer: maxTree},
	{method: http.MethodGet, name: "sources/{key}/rows/{id}", maxAnswer: maxTree},
	{method: http.MethodPost, name: "sources/{key}/rows/{id}/actions/{action}/form"},
	{method: http.MethodPost, name: "sources/{key}/rows/{id}/actions/{action}/run", slow: true},
	{method: http.MethodPost, name: "sources/{key}/notices/{id}/actions/{action}/form"},
	{method: http.MethodPost, name: "sources/{key}/notices/{id}/actions/{action}/run", slow: true},
	{method: http.MethodGet, name: "sources/{key}/rows/{id}/actions/{action}/launch"},
	{method: http.MethodGet, name: "sources/{key}/rows/{id}/actions/{action}/message"},
	{method: http.MethodPost, name: "sources/{key}/rows/{id}/actions/{action}/message"},
	{method: http.MethodPost, name: "sources/{key}/orders"},
	{method: http.MethodPost, name: "sources/{key}/refresh"},
	{method: http.MethodPost, name: "sources/{key}/page/refresh"},
	{method: http.MethodPost, name: "sources/{key}/search-count"},
	{method: http.MethodPost, name: "sources/{key}/connection/check"},
	{method: http.MethodPut, name: "sources/{key}/orders/{id}"},
	{method: http.MethodDelete, name: "sources/{key}/orders/{id}"},
	{method: http.MethodGet, name: "plugins/{name}/icon"},

	{method: http.MethodGet, name: "config"},
	{method: http.MethodGet, name: "fleets/{key}/repos"},
}

// The body cap is what the station's own dirs route reads.
var fleetDirsRoute = stationRoute{maxBody: 4 << 20, maxAnswer: 8 << 20}

func (r *Relay) fleetRoutes(mux *http.ServeMux) {
	const station = "/api/stations/{station}/"
	for _, route := range fleetRoutes {
		if route.method != http.MethodGet {
			route.maxBody = maxFleetBody
		}
		if route.maxAnswer == 0 {
			route.maxAnswer = maxList
		}
		mux.HandleFunc(route.method+" "+station+route.name, r.serveFleet(route))
	}
	mux.HandleFunc("POST "+station+"fleet-launch", r.serveFleetLaunch)
	mux.HandleFunc("POST "+station+"fleet-launch/dirs", r.serveFleetDirs)
}

// serveFleet answers a fleet's route from the station that has the fleet.
func (r *Relay) serveFleet(route stationRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.refuseStationCaller(w, req, "a station can't reach a fleet through another station") {
			return
		}
		path, raw := strings.Split(route.name, "/"), strings.Split(route.name, "/")
		for i, segment := range path {
			wildcard, ok := strings.CutPrefix(segment, "{")
			if !ok {
				continue
			}
			value := req.PathValue(strings.TrimSuffix(wildcard, "}"))
			// "." and ".." survive escaping and would name another route.
			if value == "." || value == ".." {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			path[i], raw[i] = value, url.PathEscape(value)
		}
		id, escaped := req.PathValue("station"), strings.Join(raw, "/")
		if id == r.Self {
			r.serveOwn(w, req, "/api/"+strings.Join(path, "/"), "/api/"+escaped, "this station can't serve its fleets yet")
			return
		}
		r.passOn(w, req, id, route, "/api/v1/"+escaped)
	}
}

// serveFleetLaunch launches a ship on the station the path names, under its own fleet, so no link is needed.
func (r *Relay) serveFleetLaunch(w http.ResponseWriter, req *http.Request) {
	if r.refuseStationCaller(w, req, "a station can't launch a ship through another station") {
		return
	}
	id := req.PathValue("station")
	if id == r.Self {
		r.serveOwn(w, req, "/api/ships", "/api/ships", "this station can't launch ships yet")
		return
	}
	station, ok := r.station(w, id)
	if !ok {
		return
	}
	body, ok := readBody(w, req, launchRoute.maxBody)
	if !ok || !withoutAutoMerge(w, body) {
		return
	}
	// A browser that goes away must not cut a launch short.
	status, answer, ok := r.call(w, context.WithoutCancel(req.Context()), station, launchRoute, http.MethodPost, "/api/v1/ships", body)
	if !ok {
		return
	}
	if status >= http.StatusBadRequest {
		answer = namedRefusal(station.Name, status, answer)
	}
	writeAnswer(w, status, answer)
}

// serveFleetDirs reads the folders for such a launch; its order is on that station, so one may be named.
func (r *Relay) serveFleetDirs(w http.ResponseWriter, req *http.Request) {
	if r.refuseStationCaller(w, req, "a station can't read launch orders through another station") {
		return
	}
	const path = "/launch-orders/dirs"
	if id := req.PathValue("station"); id != r.Self {
		r.passOn(w, req, id, fleetDirsRoute, "/api/v1"+path)
		return
	}
	r.serveOwn(w, req, "/api"+path, "/api"+path, "this station can't serve its launch orders yet")
}

// withoutAutoMerge refuses a launch that asks for auto-merge: only the engineer at that station may grant it.
func withoutAutoMerge(w http.ResponseWriter, body []byte) bool {
	// Decoded as the launch route decodes it, so no spelling or repeated key it would read slips past.
	var launch struct {
		AutoMerge bool `json:"auto_merge"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&launch); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return false
	}
	if launch.AutoMerge {
		writeError(w, http.StatusBadRequest, "auto-merge can't be turned on for a ship launched on another station")
		return false
	}
	return true
}
