package relay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	forwardTimeout = 20 * time.Second
	// For slow routes: an answer captures the pane per question, a merge, review or moor gives gh minutes, and a wake launches a ship.
	answerTimeout = 3 * time.Minute
	// The peer caps a whole Commodore install at five minutes, and the browser gives up at ten.
	installTimeout = 9 * time.Minute
	// The station clones before it launches.
	cloneLaunchWait = launcher.CloneTimeout + answerTimeout

	maxAnswer = 64 << 10
	maxList   = 1 << 20
	// A PR's bodies and comments or a findings file come back whole.
	maxPR = 16 << 20
	// A page is 200 items of up to 84 KiB each, which JSON escaping can grow sixfold.
	maxPage = 128 << 20
)

// stationRoute is one route that is answered by another station.
type stationRoute struct {
	method, name string
	boat         bool // a crew boat has it too
	admiral      bool // an Admiral-made item has it, and no other item
	maxBody      int64
	maxAnswer    int64
	slow         bool
	wait         time.Duration // the answer timeout for this route, whatever its slow flag says
	merges       bool          // passes this station's merge guard first
	clones       bool          // a body with clone true gets cloneLaunchWait
	outdated     bool          // an older station's merge-guard refusal means it lacks the route's feature
	icon         bool          // the answer is a plugin's image, not JSON
	unready      string        // the 503 when this station has no routes of its own to serve it
	// rewrite is the body to forward, or the refusal it writes.
	rewrite func(*Relay, http.ResponseWriter, []byte) ([]byte, bool)
}

// A body cap is never under what the ship's own station reads for that route.
var shipRoutes = []stationRoute{
	{method: http.MethodGet, name: "conversation", boat: true, maxAnswer: maxPage},
	{method: http.MethodGet, name: "skills", boat: true, maxAnswer: maxList},
	{method: http.MethodPost, name: "messages", boat: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "interrupt", boat: true, maxBody: 4096, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "answer", boat: true, maxBody: 64 << 10, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodGet, name: "usage", maxAnswer: maxList},
	{method: http.MethodPut, name: "position", maxBody: 4096, maxAnswer: maxAnswer, unready: "this station can't save positions yet"},
	{method: http.MethodPost, name: "ready-seen", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "sandbox-off", maxBody: 4096, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "input-seen", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "seen", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "dismiss", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "unfollow", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "wake", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "resume", maxBody: 4096, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "relaunch", maxBody: 4096, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "answer-review", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "fix", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "next", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "rereview", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "pr/rerequest", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "stop", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "return", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "commodore", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodGet, name: "findings", maxAnswer: maxPR},
	{method: http.MethodGet, name: "pr", maxAnswer: maxPR},
	{method: http.MethodGet, name: "stack", maxAnswer: maxPR},
	{method: http.MethodPost, name: "merge", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
	{method: http.MethodPut, name: "auto-merge", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
	{method: http.MethodPut, name: "merge-method", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
	{method: http.MethodPost, name: "update-branch", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
	{method: http.MethodPost, name: "ready-for-review", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
	{method: http.MethodPost, name: "stack", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true, merges: true},
}

var itemRoutes = []stationRoute{
	{method: http.MethodPost, name: "answer", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "submit", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "discard", maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "findings", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "remove", maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "crew-notes/retry", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "crew-notes/accept", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "crew-notes/undo", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "crew-member", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	// A refusal carries the fields read from the mission, for the editor.
	{method: http.MethodPost, name: "mission", admiral: true, maxBody: 1 << 20, maxAnswer: maxList},
	{method: http.MethodPost, name: "allow-rules", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "launch", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodPost, name: "dismiss", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "create", admiral: true, maxBody: 1 << 20, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodGet, name: "event", admiral: true, maxAnswer: maxAnswer},
	{method: http.MethodGet, name: "conversation", admiral: true, maxAnswer: maxPage},
}

func (r *Relay) Routes(mux *http.ServeMux) {
	r.bridgeRoutes(mux)
	const ship = "/api/stations/{id}/ships/{session}/"
	for _, route := range shipRoutes {
		var h http.Handler = r.serveShip(route)
		if route.merges {
			h = r.mergeGuarded(h)
		}
		mux.Handle(route.method+" "+ship+route.name, h)
		if route.boat {
			mux.HandleFunc(route.method+" "+ship+"crew/{name}/"+route.name, r.serveShip(route))
		}
	}
	r.launchRoutes(mux)
	r.fleetRoutes(mux)
	r.updateRoutes(mux)
	mux.HandleFunc("GET /api/stations/{id}/removal", r.serveRemovalCount)
	mux.HandleFunc("POST /api/stations/{id}/ships", r.serveRelayedLaunch)
	for _, route := range itemRoutes {
		session := "{session}"
		if route.admiral {
			session = inbox.AdmiralSession
		}
		mux.HandleFunc(route.method+" /api/stations/{id}/inbox/"+session+"/{item}/"+route.name, r.serveItem(route))
	}
	unlisted := func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	}
	mux.HandleFunc("/api/stations/{id}/ships/", unlisted)
	// Without its own pattern the mux redirects it to the one above; one naming no method conflicts with the station links routes.
	mux.HandleFunc("GET /api/stations/{id}/ships", unlisted)
}

// serveShip answers a ship's route from the station that runs the ship.
func (r *Relay) serveShip(route stationRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		path, raw, ok := r.shipTarget(w, req)
		if !ok {
			return
		}
		r.serve(w, req, req.PathValue("id"), route, "/ships"+path+"/"+route.name, "/ships"+raw+"/"+route.name,
			cmp.Or(route.unready, "this station can't serve its ships yet"))
	}
}

// serveItem answers an Inbox item's action from the station that holds the item.
func (r *Relay) serveItem(route stationRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.refuseStationCaller(w, req, "a station can't reach a ship through another station") {
			return
		}
		session, item, note := req.PathValue("session"), req.PathValue("item"), req.PathValue("note")
		if route.admiral {
			session = inbox.AdmiralSession
		}
		if session == "." || session == ".." || item == "." || item == ".." || note == "." || note == ".." || strings.EqualFold(item, inbox.AdmiralSession) {
			writeError(w, http.StatusNotFound, "item not found")
			return
		}
		name, rawName := route.name, route.name
		if note != "" {
			name = strings.Replace(name, "{note}", note, 1)
			rawName = strings.Replace(rawName, "{note}", url.PathEscape(note), 1)
		}
		r.serve(w, req, req.PathValue("id"), route, "/inbox/"+session+"/"+item+"/"+name, "/inbox/"+url.PathEscape(session)+"/"+url.PathEscape(item)+"/"+rawName,
			"this station can't act on its Inbox yet")
	}
}

// serve answers a checked call here or on the station with id; path and raw follow "/api".
func (r *Relay) serve(w http.ResponseWriter, req *http.Request, id string, route stationRoute, path, raw, unready string) {
	if id == r.Self {
		r.serveOwn(w, req, "/api"+path, "/api"+raw, unready)
		return
	}
	r.passOn(w, req, id, route, "/api/v1"+raw)
}

// passOn forwards req to target on the paired station with id, and answers with what it says.
func (r *Relay) passOn(w http.ResponseWriter, req *http.Request, id string, route stationRoute, target string) {
	station, ok := r.station(w, id)
	if !ok {
		return
	}
	var body []byte
	if route.maxBody > 0 {
		if body, ok = readBody(w, req, route.maxBody); !ok {
			return
		}
		if route.clones {
			// A body that doesn't decode is the station's to refuse.
			if _, clone, _ := launchFlags(body); clone {
				route.wait = cloneLaunchWait
			}
		}
		if route.rewrite != nil {
			if body, ok = route.rewrite(r, w, body); !ok {
				return
			}
		}
	}
	if req.URL.RawQuery != "" {
		target += "?" + req.URL.RawQuery
	}
	status, header, answer, ok := r.call(w, req.Context(), station, route, req.Method, target, body)
	switch {
	case !ok:
	case route.icon:
		writeIcon(w, station, status, header.Get("Content-Type"), answer)
	default:
		writeAnswer(w, status, answer)
	}
}

// writeIcon passes on a png or svg, or the station's JSON refusal, and nothing else.
func writeIcon(w http.ResponseWriter, station auth.PairedStation, status int, contentType string, answer []byte) {
	kind, _, _ := mime.ParseMediaType(contentType)
	switch {
	case status == http.StatusOK && (kind == "image/png" || kind == "image/svg+xml"):
		// An svg opened on its own would otherwise run as this Admiral's page.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Header().Set("Content-Type", kind)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(answer)
	case (status < http.StatusOK || status >= http.StatusMultipleChoices) && kind == "application/json":
		writeAnswer(w, status, answer)
	default:
		// The station's caching was copied for its own answer, not for this refusal.
		w.Header().Del("Cache-Control")
		writeError(w, http.StatusBadGateway, station.Name+" answered with an icon that is not png or svg")
	}
}

func readBody(w http.ResponseWriter, req *http.Request, max int64) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, max))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "the request body could not be read: "+err.Error())
		return nil, false
	}
	return body, true
}

// shipTarget is "/<session>[/crew/<name>]" of a relayed call, plain and escaped, or the refusal it writes.
func (r *Relay) shipTarget(w http.ResponseWriter, req *http.Request) (path, raw string, ok bool) {
	if r.refuseStationCaller(w, req, "a station can't reach a ship through another station") {
		return "", "", false
	}
	session, boat := req.PathValue("session"), req.PathValue("name")
	// "." and ".." survive escaping and would name another route.
	if session == "." || session == ".." {
		writeError(w, http.StatusNotFound, "ship not found")
		return "", "", false
	}
	// An Admiral-made item is no ship's, and has its own routes; APFS folds case. A "_" session is a stand-in on the
	// station, a shell rather than a ship.
	if strings.HasPrefix(session, "_") {
		writeError(w, http.StatusNotFound, "ship not found")
		return "", "", false
	}
	if boat == "." || boat == ".." {
		writeError(w, http.StatusNotFound, "crew boat not found")
		return "", "", false
	}
	path, raw = "/"+session, "/"+url.PathEscape(session)
	if boat != "" {
		path, raw = path+"/crew/"+boat, raw+"/crew/"+url.PathEscape(boat)
	}
	return path, raw, true
}

// The middleware lets a station token through, and a relayed call must not be relayed again.
func (r *Relay) refuseStationCaller(w http.ResponseWriter, req *http.Request, msg string) bool {
	if r.StationOf == nil || r.StationOf(req) == "" {
		return false
	}
	writeError(w, http.StatusForbidden, msg)
	return true
}

// The owning station trusts this one's token, so the engineer's merge guard has to hold here.
func (r *Relay) mergeGuarded(next http.Handler) http.Handler {
	if r.MergeGuard == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusForbidden, "merging is not available")
		})
	}
	return r.MergeGuard(next)
}

// guardedIf is next behind the merge guard when merges.
func (r *Relay) guardedIf(merges bool, next http.Handler) http.Handler {
	if merges {
		return r.mergeGuarded(next)
	}
	return next
}

// serveOwn answers a call addressed to this station's own ID from its own route.
func (r *Relay) serveOwn(w http.ResponseWriter, req *http.Request, path, raw, unready string) {
	if r.Local == nil {
		writeError(w, http.StatusServiceUnavailable, unready)
		return
	}
	own := req.Clone(req.Context())
	own.URL.Path, own.URL.RawPath = path, raw
	r.Local.ServeHTTP(w, own)
}

// station is the paired station with id that can be called, or the refusal it writes.
func (r *Relay) station(w http.ResponseWriter, id string) (auth.PairedStation, bool) {
	station, ok := r.paired(id)
	if !ok {
		writeError(w, http.StatusNotFound, "no such station")
		return station, false
	}
	if station.Token == "" {
		writeError(w, http.StatusServiceUnavailable, station.Name+" hasn't finished joining")
		return station, false
	}
	return station, true
}

func (r *Relay) paired(id string) (auth.PairedStation, bool) {
	for _, s := range r.Stations.PairedStations() {
		if s.ID == id {
			return s, true
		}
	}
	return auth.PairedStation{}, false
}

// call is the station's answer to one request, or the failure it writes; a refused token keeps its status.
func (r *Relay) call(w http.ResponseWriter, ctx context.Context, station auth.PairedStation, route stationRoute, method, target string, body []byte) (int, http.Header, []byte, bool) {
	timeout, fallback := r.Timeout, forwardTimeout
	if route.slow {
		timeout, fallback = r.AnswerTimeout, answerTimeout
	}
	if timeout == 0 {
		timeout = fallback
	}
	if route.wait > 0 {
		timeout = route.wait
	}
	ctx, cancel := r.deadline(ctx, timeout)
	defer cancel()
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	// Status 0 is a call that may have reached the station; one that never left counts as refused.
	fail := func(err error) (int, http.Header, []byte, bool) {
		unreached(w, station, err)
		if !connected.Load() {
			return http.StatusBadGateway, nil, nil, false
		}
		return 0, nil, nil, false
	}
	out, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(station.URL, "/")+target, bytes.NewReader(body))
	if err != nil {
		return fail(err)
	}
	if len(body) > 0 {
		out.Header.Set("Content-Type", "application/json")
	}
	out.Header.Set("Authorization", "Bearer "+station.Token)
	resp, err := r.client().Do(out)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, route.maxAnswer+1))
	if err != nil {
		return fail(err)
	}
	if what := olderRefusal(answer); route.merges && resp.StatusCode == http.StatusForbidden && what != "" {
		msg := station.Name + " refused this " + what + "; it may need an update"
		if route.outdated {
			msg = station.Name + " needs an update for this"
		}
		writeError(w, http.StatusBadGateway, msg)
		return resp.StatusCode, nil, nil, false
	}
	// A 401 passed on would tell the browser it is signed out of this Admiral.
	if refusedToken(resp.StatusCode) {
		writeError(w, http.StatusBadGateway, station.Name+" refused this Admiral's token")
		return resp.StatusCode, nil, nil, false
	}
	// Cut JSON would read as a broken page, so an answer over the cap is refused whole.
	if int64(len(answer)) > route.maxAnswer {
		writeError(w, http.StatusBadGateway, station.Name+" answered with too much")
		return 0, nil, nil, false
	}
	if cache := resp.Header.Get("Cache-Control"); cache != "" {
		w.Header().Set("Cache-Control", cache)
	}
	return resp.StatusCode, resp.Header, answer, true
}

func writeAnswer(w http.ResponseWriter, status int, answer []byte) {
	// Never the station's content type: its answer is served from this Admiral's origin.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(answer)
}

// unreached answers for a call the station gave no answer to.
func unreached(w http.ResponseWriter, station auth.PairedStation, err error) {
	if reason := lookupReason(err); reason != "" {
		writeError(w, http.StatusBadGateway, reason)
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, station.Name+" did not answer in time")
		return
	}
	writeError(w, http.StatusBadGateway, station.Name+" is offline")
}

func refusedToken(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

// An owner from before a paired station could accept risks refuses with exactly this.
const olderRiskRefusal = "risks are accepted and withdrawn only in this Admiral's own page"

// An owner that does not yet let a station past a guard answers with that guard's refusal; this names what it refused.
func olderRefusal(answer []byte) string {
	var refusal struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(answer, &refusal) != nil {
		return ""
	}
	switch refusal.Error {
	case server.MergeRefusedMessage:
		return "merge"
	case olderRiskRefusal:
		return "change to its risk acceptance"
	}
	return ""
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
