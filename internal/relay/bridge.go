package relay

import "net/http"

func (r *Relay) bridgeRoutes(mux *http.ServeMux) {
	const bridge = "GET /ws/stations/{id}/bridge/{session}"
	mux.HandleFunc(bridge, r.serveBridge)
	mux.HandleFunc(bridge+"/crew/{name}", r.serveBridge)
}

func (r *Relay) serveBridge(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotImplemented, "not implemented")
}
