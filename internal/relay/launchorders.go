package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// The launch-orders reads another station answers for the launch dialog; add a route here and to docs/api.md.
var launchReadRoutes = []shipRoute{
	{method: http.MethodGet, name: "station", maxAnswer: maxList},
	// The body cap is what the station's own dirs route reads.
	{method: http.MethodPost, name: "dirs", maxBody: 4 << 20, maxAnswer: 8 << 20},
	{method: http.MethodGet, name: "skills", maxAnswer: maxList},
	{method: http.MethodGet, name: "crew", maxAnswer: maxList},
}

func (r *Relay) launchRoutes(mux *http.ServeMux) {
	const orders = "/api/stations/{id}/launch-orders/"
	for _, route := range launchReadRoutes {
		mux.HandleFunc(route.method+" "+orders+route.name, r.serveLaunchRead(route))
	}
	mux.HandleFunc(orders, func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
}

// serveLaunchRead answers a launch-orders read from the station the launch would run on.
func (r *Relay) serveLaunchRead(route shipRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.refuseStationCaller(w, req, "a station can't read launch orders through another station") {
			return
		}
		path := "/launch-orders/" + route.name
		if req.PathValue("id") == r.Self {
			r.serveOwn(w, req, "/api"+path, "/api"+path, "this station can't serve its launch orders yet")
			return
		}
		station, ok := r.station(w, req.PathValue("id"))
		if !ok {
			return
		}
		var body []byte
		if route.maxBody > 0 {
			var err error
			if body, err = io.ReadAll(http.MaxBytesReader(w, req.Body, route.maxBody)); err != nil {
				writeError(w, http.StatusRequestEntityTooLarge, "the request body could not be read: "+err.Error())
				return
			}
			if !forwardableDirs(w, body) {
				return
			}
		}
		target := "/api/v1" + path
		if req.URL.RawQuery != "" {
			target += "?" + req.URL.RawQuery
		}
		r.forward(w, req.Context(), station, route, req.Method, target, body)
	}
}

// forwardableDirs refuses a dirs body that names an order: an order launches only from this station for now.
func forwardableDirs(w http.ResponseWriter, body []byte) bool {
	// Decoded as the dirs route decodes it, so no spelling it would read slips past.
	var order struct {
		Source  string `json:"source"`
		OrderID string `json:"order_id"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&order); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return false
	}
	if order.Source != "" || order.OrderID != "" {
		writeError(w, http.StatusBadRequest, "orders launch on this station for now")
		return false
	}
	return true
}
