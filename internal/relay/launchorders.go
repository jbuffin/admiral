package relay

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
)

// The launch-orders reads another station answers for the launch dialog; add a route here and to docs/api.md.
var launchReadRoutes = []stationRoute{
	{method: http.MethodGet, name: "station", maxAnswer: maxList},
	// The body cap is what the station's own dirs route reads.
	{method: http.MethodPost, name: "dirs", maxBody: 4 << 20, maxAnswer: 8 << 20, rewrite: (*Relay).dirsFor},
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
func (r *Relay) serveLaunchRead(route stationRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.refuseStationCaller(w, req, "a station can't read launch orders through another station") {
			return
		}
		path := "/launch-orders/" + route.name
		if req.PathValue("id") == r.Self {
			r.serveOwn(w, req, "/api"+path, "/api"+path, "this station can't serve its launch orders yet")
			return
		}
		r.passOn(w, req, req.PathValue("id"), route, "/api/v1"+path)
	}
}

// dirsFor puts the repo and text of the order a dirs body names in place of the name, since only this station has its
// source.
func (r *Relay) dirsFor(w http.ResponseWriter, body []byte) ([]byte, bool) {
	// Decoded as the dirs route decodes it, so no spelling it would read slips past.
	var asked struct {
		Source  string `json:"source"`
		OrderID string `json:"order_id"`
	}
	var fields map[string]json.RawMessage
	err := cmp.Or(json.NewDecoder(bytes.NewReader(body)).Decode(&asked), json.NewDecoder(bytes.NewReader(body)).Decode(&fields))
	if err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return nil, false
	}
	if asked.Source == "" && asked.OrderID == "" {
		return body, true
	}
	if r.Orders == nil {
		writeError(w, http.StatusServiceUnavailable, "this station can't read its orders for another station yet")
		return nil, false
	}
	order, lerr := r.Orders.ResolveOrder(asked.Source, asked.OrderID)
	if lerr != nil {
		writeError(w, lerr.Status, lerr.Msg)
		return nil, false
	}
	dropKeys(fields, "source", "order_id", "repo", "text")
	fields["repo"], _ = json.Marshal(order.Repo)
	fields["text"], _ = json.Marshal(order.Text)
	out, err := json.Marshal(fields)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return nil, false
	}
	return out, true
}
