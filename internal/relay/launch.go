package relay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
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
	// Every spelling is sent on, so any one of them being true counts.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(body, &fields)
	route := launchRoute
	route.merges = anyTrue(fields, "auto_merge")
	if anyTrue(fields, "clone") {
		route.wait = cloneLaunchWait
	}
	// AdmiralBot turns auto-merge on for its fleet's launch with no merge token, as on this station.
	botFleet, isBot := actor.FleetOf(req.Context())
	var launch http.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var bot *botLaunch
		if isBot {
			asked, ok := r.botAsks(w, req.Context(), botFleet, body)
			if !ok {
				return
			}
			bot = asked
		}
		r.launchOn(w, req, station, route, body, bot)
	})
	// Checked before launchFor claims an order, so a refusal leaves it launchable.
	r.guardedIf(route.merges && !isBot, launch).ServeHTTP(w, req)
}

func (r *Relay) launchOn(w http.ResponseWriter, req *http.Request, station auth.PairedStation, route stationRoute, body []byte, bot *botLaunch) {
	body, link, claim, release, ok := r.launchFor(w, station, body, bot)
	if !ok {
		return
	}
	// Nothing is kept of an issue claim: once the station answers, its ship's claim is the one the group reads.
	if release != nil {
		defer release()
	}
	// A browser that goes away must not cut a launch short, or leave its ship without the link.
	path := "/api/v1/ships"
	if route.merges {
		// An older owner would take auto_merge from any station, so it is only trusted with the mark of a checked token.
		path += "?" + launcher.MergeCheckedQuery + "=1"
	}
	held := &heldAnswer{ResponseWriter: w}
	status, _, answer, ok := r.call(held, context.WithoutCancel(req.Context()), station, route, http.MethodPost, path, body)
	if claim != nil {
		settle(claim, status, answer, ok)
	}
	// The same cases that leave the order held.
	unanswered := status < http.StatusBadRequest && !(ok && status == http.StatusCreated)
	if !ok {
		writeAnswer(w, held.status, markUnanswered(held.body.Bytes(), unanswered))
		return
	}
	if status == http.StatusCreated {
		r.recordLaunch(station.ID)
	}
	reworded := false
	if bot == nil {
		answer = heldThere(station, status, answer)
	} else if answer, reworded = r.botHeld(station, status, answer); !reworded {
		answer = r.botAnswer(bot, station.ID, status, answer)
	}
	switch {
	// The wording for AdmiralBot already names the station.
	case status >= http.StatusBadRequest && !reworded:
		answer = namedRefusal(station.Name, status, answer)
	case status == http.StatusCreated && link != nil:
		if _, _, why := r.Links.MakeLink(link); why != "" {
			log.Printf("admiral: a ship launched on station %s, but its fleet link failed: %s", station.ID, why)
			answer = withField(answer, "link_error", why)
		}
	}
	if status >= http.StatusMultipleChoices && status < http.StatusBadRequest {
		answer = namedRefusal(station.Name, status, answer)
	}
	writeAnswer(w, status, markUnanswered(answer, unanswered))
}

// The mark this station alone sets on a launch: it was sent and no answer says what became of it.
const unansweredField = "unanswered"

func markUnanswered(answer []byte, unanswered bool) []byte {
	var fields map[string]json.RawMessage
	object := json.Unmarshal(answer, &fields) == nil && fields != nil
	// Untouched when there is nothing to add or drop, so the answer goes on as the station wrote it.
	if !unanswered && (!object || !hasKey(fields, unansweredField)) {
		return answer
	}
	if !object {
		fields = map[string]json.RawMessage{}
	}
	dropKeys(fields, unansweredField)
	if unanswered {
		fields[unansweredField] = json.RawMessage("true")
	}
	out, _ := json.Marshal(fields)
	return out
}

func hasKey(fields map[string]json.RawMessage, name string) bool {
	for key := range fields {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// heldAnswer keeps back what a failed call writes, so the launch can be marked first.
type heldAnswer struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *heldAnswer) WriteHeader(status int)      { w.status = status }
func (w *heldAnswer) Write(b []byte) (int, error) { return w.body.Write(b) }

// settle tells the claim what became of its call; without an error status the station may be running the ship.
func settle(claim *launcher.OrderClaim, status int, answer []byte, answered bool) {
	switch {
	case status >= http.StatusBadRequest:
		claim.Refused()
	case answered && status == http.StatusCreated:
		var started struct {
			Ship struct {
				Session string `json:"session"`
			} `json:"ship"`
		}
		// A ship that cannot be read is held by its station alone.
		_ = json.Unmarshal(answer, &started)
		session := started.Ship.Session
		// The name is stored and shown in this station's refusals.
		if !launcher.IsSessionName(session) {
			session = ""
		}
		claim.Sent(session)
	default:
		claim.Unanswered()
	}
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

// launchFor is the body to send station, the link to make once it has started the ship and the claim on the order or
// issues it names, or the refusal it writes.
func (r *Relay) launchFor(w http.ResponseWriter, station auth.PairedStation, body []byte, bot *botLaunch) (forward []byte, link []auth.FleetRef, claim *launcher.OrderClaim, release func(), ok bool) {
	var asked struct {
		Fleet        string   `json:"fleet"`
		StationFleet string   `json:"station_fleet"`
		Link         bool     `json:"link"`
		Source       string   `json:"source"`
		OrderID      string   `json:"order_id"`
		Stack        bool     `json:"stack"`
		Anyway       bool     `json:"anyway"`
		Issues       []string `json:"issues"`
	}
	var fields map[string]json.RawMessage
	err := cmp.Or(json.Unmarshal(body, &asked), json.Unmarshal(body, &fields))
	refuse := func(status int, msg string) ([]byte, []auth.FleetRef, *launcher.OrderClaim, func(), bool) {
		writeError(w, status, msg)
		return nil, nil, nil, nil, false
	}
	ordered := asked.Source != "" || asked.OrderID != ""
	switch {
	case err != nil || fields == nil:
		return refuse(http.StatusBadRequest, "request is not a JSON object")
	case asked.Source == config.ReservedSourceKey:
		return refuse(http.StatusBadRequest, "launch a campaign's child through its campaign")
	case ordered && len(asked.Issues) > 0:
		return refuse(http.StatusBadRequest, "issues go only on a launch with no source")
	case (ordered || len(asked.Issues) > 0) && r.Orders == nil:
		return refuse(http.StatusServiceUnavailable, "this station can't launch its orders on another station yet")
	case !r.HasFleet(asked.Fleet):
		return refuse(http.StatusNotFound, "this station has no fleet "+asked.Fleet)
	}
	fleet, link, ok := r.fleetOn(w, station, asked.Fleet, asked.StationFleet, asked.Link)
	if !ok {
		return nil, nil, nil, nil, false
	}
	drop := []string{"fleet", "station_fleet", "link", "source", "order_id", "issues", "order", "order_station", "launching_fleet", "launching_station"}
	if ordered {
		drop = append(drop, "text")
	}
	byFleet := ""
	if bot != nil {
		// AdmiralBot's never opens a second ship on a held order.
		drop = append(drop, "anyway")
		asked.Anyway, byFleet = false, bot.req.Fleet
	}
	dropKeys(fields, drop...)
	if bot != nil && !ordered {
		// What was checked is what is sent, whichever spellings the body had.
		dropKeys(fields, "text")
		fields["text"], _ = json.Marshal(launcher.ForwardedClosingSteps(bot.req, bot.req.Text))
	}
	fields["fleet"], _ = json.Marshal(fleet)
	// What is claimed here is what is sent.
	if len(asked.Issues) > 0 {
		fields["issues"], _ = json.Marshal(asked.Issues)
	}
	// The running station can't know which fleet launched, so the relay names it; the station comes from the caller's token.
	fields["launching_fleet"], _ = json.Marshal(asked.Fleet)
	// Claimed last, so a refusal above leaves no order or issue held.
	if ordered {
		got, lerr := r.Orders.ClaimOrder(launcher.OrderAsk{Source: asked.Source, OrderID: asked.OrderID,
			Stack: asked.Stack, Anyway: asked.Anyway, Station: station.ID, StationName: station.Name, ByFleet: byFleet})
		if lerr != nil {
			refusal := lerr.Body()
			if bot != nil {
				delete(refusal, "held_by")
			}
			writeJSON(w, lerr.Status, refusal)
			return nil, nil, nil, nil, false
		}
		claim = &got
		if bot != nil {
			got.Order.Text = launcher.ForwardedClosingSteps(bot.req, got.Order.Text)
		}
		fields["source"], _ = json.Marshal(asked.Source)
		fields["order_id"], _ = json.Marshal(got.OrderID)
		fields["order"], _ = json.Marshal(got.Order)
	}
	if len(asked.Issues) > 0 {
		var lerr *launcher.Error
		if release, lerr = r.Orders.ClaimIssues(asked.Issues, asked.Anyway, byFleet); lerr != nil {
			// The holder is this station's ship, and the sheet offers Launch anyway only when the holder's station is named.
			// AdmiralBot's names no ship, so it gets no holder fields at all.
			if bot != nil {
				lerr.HeldBy = ""
			} else if lerr.HeldBy != "" {
				lerr.HeldStationID = r.Self
				if r.SelfName != nil {
					lerr.HeldStation = r.SelfName()
				}
			}
			writeJSON(w, lerr.Status, lerr.Body())
			return nil, nil, nil, nil, false
		}
	}
	forward, err = json.Marshal(fields)
	if err != nil {
		if claim != nil {
			claim.Refused()
		}
		if release != nil {
			release()
		}
		return refuse(http.StatusBadRequest, "request is not valid JSON: "+err.Error())
	}
	return forward, link, claim, release, true
}

// dropKeys deletes every spelling of names: a station matches keys in any case, so one could outrank what was checked here.
func dropKeys(fields map[string]json.RawMessage, names ...string) {
	for key := range fields {
		if slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(key, name) }) {
			delete(fields, key)
		}
	}
}

// anyTrue says whether any spelling of name is true.
func anyTrue(fields map[string]json.RawMessage, name string) bool {
	for key, value := range fields {
		if strings.EqualFold(key, name) && string(value) == "true" {
			return true
		}
	}
	return false
}

// fleetOn is the fleet of station a launch of this station's fleet uses, and the link it still has to make.
func (r *Relay) fleetOn(w http.ResponseWriter, station auth.PairedStation, fleet, chosen string, makeLink bool) (string, []auth.FleetRef, bool) {
	refuse := func(code, msg string) (string, []auth.FleetRef, bool) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": msg, "code": code})
		return "", nil, false
	}
	member, _, _ := r.Links.LinkedFleet(r.Self, fleet, station.ID)
	switch {
	case member != "" && makeLink && chosen != "" && chosen != member:
		return refuse("link_conflict", fmt.Sprintf("fleet %s is already linked with fleet %s on %s; change the link in Settings",
			fleet, member, station.Name))
	case member != "":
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

// heldRefusal is what this station reads of a held-issue refusal another one answers.
type heldRefusal struct {
	Error         string `json:"error"`
	Cause         string `json:"cause"`
	HeldBy        string `json:"held_by"`
	HeldStation   string `json:"held_station"`
	HeldStationID string `json:"held_station_id"`
}

func heldShip(status int, answer []byte) (heldRefusal, bool) {
	var got heldRefusal
	ok := status == http.StatusConflict && json.Unmarshal(answer, &got) == nil && got.Cause == launcher.CauseIssueHeld && got.HeldBy != ""
	return got, ok
}

// heldThere names station as the holder's when a held refusal names none, so it is the station's own ship.
// The name and ID are the paired record's, never the answer's.
func heldThere(station auth.PairedStation, status int, answer []byte) []byte {
	got, ok := heldShip(status, answer)
	if !ok || got.HeldStation != "" || got.HeldStationID != "" {
		return answer
	}
	return withField(withField(answer, "held_station", station.Name), "held_station_id", station.ID)
}

// botHeld rewords a held refusal for AdmiralBot, which is told the holder's fleet and station and never its ship.
// ok is false for any other answer.
func (r *Relay) botHeld(station auth.PairedStation, status int, answer []byte) ([]byte, bool) {
	got, ok := heldShip(status, answer)
	if !ok {
		return answer, false
	}
	id, name := station.ID, station.Name
	if got.HeldStationID != "" {
		id, name = got.HeldStationID, cmp.Or(chatText(got.HeldStation, maxChatName), "another station")
	}
	ship := "a ship"
	listed, _ := r.Listing(id)
	for _, raw := range listed {
		var sh struct {
			Session   string `json:"session"`
			Fleet     string `json:"fleet"`
			FleetName string `json:"fleet_name"`
		}
		if json.Unmarshal(raw, &sh) == nil && sh.Session == got.HeldBy {
			if fleet := chatText(cmp.Or(sh.FleetName, sh.Fleet), maxChatName); fleet != "" {
				ship = "a ship in fleet " + fleet
			}
		}
	}
	if id == r.Self && r.OwnFleet != nil {
		if fleet := chatText(r.OwnFleet(got.HeldBy), maxChatName); fleet != "" {
			ship = "a ship in fleet " + fleet
		}
	}
	what := "issue"
	if strings.HasPrefix(got.Error, "this PR ") {
		what = "PR"
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(answer, &fields)
	dropKeys(fields, "error", "held_by", "held_station", "held_station_id")
	fields["error"], _ = json.Marshal("this " + what + " already has a ship (" + ship + " on " + name + ")")
	out, _ := json.Marshal(fields)
	return out, true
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
func withField(answer []byte, key string, value any) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(answer, &fields) != nil || fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields[key], _ = json.Marshal(value)
	out, _ := json.Marshal(fields)
	return out
}
