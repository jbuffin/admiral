package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/auth"
)

// The body cap is what the station's own launch route reads.
var launchRoute = stationRoute{maxBody: 4 << 20, maxAnswer: maxList, slow: true}

// serveRelayedLaunch launches a ship on the station the path names, under that station's fleet.
func (r *Relay) serveRelayedLaunch(w http.ResponseWriter, req *http.Request) {
	if r.refuseStationCaller(w, req, "a station can't launch a ship through another station") {
		return
	}
	id := req.PathValue("id")
	if id == r.Self {
		own := &statusWriter{ResponseWriter: w}
		r.serveOwn(own, req, "/api/ships", "/api/ships", "this station can't launch ships yet")
		if own.status == http.StatusCreated {
			r.recordLaunch(id)
		}
		return
	}
	station, ok := r.station(w, id)
	if !ok {
		return
	}
	body, ok := readBody(w, req, launchRoute.maxBody)
	if !ok {
		return
	}
	body, link, ok := r.launchFor(w, station, body)
	if !ok {
		return
	}
	// A browser that goes away must not cut a launch short, or leave its ship without the link.
	status, answer, ok := r.call(w, context.WithoutCancel(req.Context()), station, launchRoute, http.MethodPost, "/api/v1/ships", body)
	if !ok {
		return
	}
	if status == http.StatusCreated {
		r.recordLaunch(station.ID)
	}
	switch {
	case status >= http.StatusBadRequest:
		answer = namedRefusal(station.Name, status, answer)
	case status == http.StatusCreated && link != nil:
		if _, _, why := r.Links.MakeLink(link); why != "" {
			log.Printf("admiral: a ship launched on station %s, but its fleet link failed: %s", station.ID, why)
			answer = withField(answer, "link_error", why)
		}
	}
	writeAnswer(w, status, answer)
}

// The ship already runs, so a failure here is only logged.
func (r *Relay) recordLaunch(station string) {
	if err := r.Recents.RecordLaunch(station); err != nil {
		log.Printf("admiral: a ship launched on station %s, but it was not kept as recent: %v", station, err)
	}
}

// statusWriter keeps the status a handler answered with.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// launchFor is the body to send station, and the link to make once it has started the ship, or the refusal it writes.
func (r *Relay) launchFor(w http.ResponseWriter, station auth.PairedStation, body []byte) (forward []byte, link []auth.FleetRef, ok bool) {
	var asked struct {
		Fleet        string   `json:"fleet"`
		StationFleet string   `json:"station_fleet"`
		Link         bool     `json:"link"`
		Source       string   `json:"source"`
		OrderID      string   `json:"order_id"`
		Issues       []string `json:"issues"`
	}
	var fields map[string]json.RawMessage
	err := cmp.Or(json.Unmarshal(body, &asked), json.Unmarshal(body, &fields))
	if err != nil || fields == nil {
		writeError(w, http.StatusBadRequest, "request is not a JSON object")
		return nil, nil, false
	}
	if asked.Source != "" || asked.OrderID != "" || len(asked.Issues) > 0 {
		writeError(w, http.StatusBadRequest, ordersStayHere)
		return nil, nil, false
	}
	if !r.HasFleet(asked.Fleet) {
		writeError(w, http.StatusNotFound, "this station has no fleet "+asked.Fleet)
		return nil, nil, false
	}
	fleet, link, ok := r.fleetOn(w, station, asked.Fleet, asked.StationFleet, asked.Link)
	if !ok {
		return nil, nil, false
	}
	// The station matches keys in any case, so every spelling goes, or one could outrank what was checked here.
	for key := range fields {
		if slices.ContainsFunc([]string{"fleet", "station_fleet", "link", "source", "order_id", "issues"},
			func(name string) bool { return strings.EqualFold(key, name) }) {
			delete(fields, key)
		}
	}
	fields["fleet"], _ = json.Marshal(fleet)
	forward, err = json.Marshal(fields)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return nil, nil, false
	}
	return forward, link, true
}

// fleetOn is the fleet of station a launch of this station's fleet uses, and the link it still has to make.
func (r *Relay) fleetOn(w http.ResponseWriter, station auth.PairedStation, fleet, chosen string, makeLink bool) (string, []auth.FleetRef, bool) {
	refuse := func(code, msg string) (string, []auth.FleetRef, bool) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": msg, "code": code})
		return "", nil, false
	}
	member, held, linked := r.Links.LinkedFleet(r.Self, fleet, station.ID)
	switch {
	case linked && member == "":
		return refuse("link_conflict", fmt.Sprintf("fleet %s is in a link (%s) with no fleet on %s; edit the links in Settings first",
			fleet, r.describe(held), station.Name))
	case linked && makeLink && chosen != "" && chosen != member:
		return refuse("link_conflict", fmt.Sprintf("fleet %s is already linked with fleet %s on %s; change the link in Settings",
			fleet, member, station.Name))
	case linked:
		return cmp.Or(chosen, member), nil, true
	case chosen == "" || !makeLink:
		return refuse("link_needed", fmt.Sprintf("no link joins fleet %s with a fleet on %s", fleet, station.Name))
	}
	link := []auth.FleetRef{{Station: r.Self, Fleet: fleet}, {Station: station.ID, Fleet: chosen}}
	if status, why := r.Links.CheckLink(link); why != "" {
		writeError(w, status, station.Name+": "+why)
		return "", nil, false
	}
	return chosen, link, true
}

// describe names a link's fleets and their stations.
func (r *Relay) describe(link []auth.FleetRef) string {
	names := make([]string, len(link))
	for i, f := range link {
		on := "this station"
		if f.Station != r.Self {
			// A member that is no longer paired has only its ID.
			other, _ := r.paired(f.Station)
			on = cmp.Or(other.Name, f.Station)
		}
		names[i] = f.Fleet + " on " + on
	}
	return strings.Join(names, ", ")
}

// namedRefusal puts the station's name on its error and keeps whatever else it said.
func namedRefusal(name string, status int, answer []byte) []byte {
	var fields map[string]json.RawMessage
	var why string
	if json.Unmarshal(answer, &fields) != nil || json.Unmarshal(fields["error"], &why) != nil {
		why = fmt.Sprintf("answered %d %s", status, http.StatusText(status))
	}
	return withField(answer, "error", name+": "+why)
}

// withField is the JSON object answer with key set; an answer that is no object is replaced.
func withField(answer []byte, key, value string) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(answer, &fields) != nil || fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields[key], _ = json.Marshal(value)
	out, _ := json.Marshal(fields)
	return out
}
