package relay

import "net/http"

// Another station's update routes, as it names them after /api/; unlike a fleet's, no body or query goes with them.
var updateRoutes = []stationRoute{
	{method: http.MethodGet, name: "update", maxAnswer: maxAnswer},
	// Homebrew's lines have no byte cap, and a failed restart answers with them too.
	{method: http.MethodGet, name: "update/upgrade", maxAnswer: maxList},
	{method: http.MethodPost, name: "update/upgrade", maxAnswer: maxAnswer, merges: true, outdated: true},
	{method: http.MethodPost, name: "update/restart", maxAnswer: maxList, merges: true, outdated: true},
}

func (r *Relay) updateRoutes(mux *http.ServeMux) {
	for _, route := range updateRoutes {
		h := r.guardedIf(route.merges, r.serveUpdate(route))
		mux.Handle(route.method+" /api/stations/{station}/"+route.name, h)
	}
}

func (r *Relay) serveUpdate(route stationRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.refuseStationCaller(w, req, "a station can't update a station through another station") {
			return
		}
		id, path := req.PathValue("station"), "/"+route.name
		if id == r.Self {
			r.serveOwn(w, req, "/api"+path, "/api"+path, "this station can't update itself yet")
			return
		}
		station, ok := r.station(w, id)
		if !ok {
			return
		}
		// Not passOn: it forwards the caller's query.
		if status, _, answer, ok := r.call(w, req.Context(), station, route, route.method, "/api/v1"+path, nil); ok {
			writeAnswer(w, status, answer)
		}
	}
}
