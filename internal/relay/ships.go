package relay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
)

const (
	forwardTimeout = 20 * time.Second
	// An answer can capture the pane for a few seconds per question; the page waits this long too.
	answerTimeout = 3 * time.Minute

	maxAnswer = 64 << 10
	maxList   = 1 << 20
	// A page is 200 items of up to 84 KiB each, which JSON escaping can grow sixfold.
	maxPage = 128 << 20
)

// shipRoute is one route of a ship that is answered by the station running it.
type shipRoute struct {
	method, name string
	boat         bool // a crew boat has it too
	maxBody      int64
	maxAnswer    int64
	slow         bool
	unready      string // the 503 when this station has no routes of its own to serve it
}

// A body cap is never under what the ship's own station reads for that route.
var shipRoutes = []shipRoute{
	{method: http.MethodGet, name: "conversation", boat: true, maxAnswer: maxPage},
	{method: http.MethodGet, name: "skills", boat: true, maxAnswer: maxList},
	{method: http.MethodPost, name: "messages", boat: true, maxBody: 1 << 20, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "interrupt", boat: true, maxBody: 4096, maxAnswer: maxAnswer},
	{method: http.MethodPost, name: "answer", boat: true, maxBody: 64 << 10, maxAnswer: maxAnswer, slow: true},
	{method: http.MethodGet, name: "usage", maxAnswer: maxList},
	{method: http.MethodPut, name: "position", maxBody: 4096, maxAnswer: maxAnswer, unready: "this station can't save positions yet"},
}

func (r *Relay) Routes(mux *http.ServeMux) {
	r.bridgeRoutes(mux)
	const ship = "/api/stations/{id}/ships/{session}/"
	for _, route := range shipRoutes {
		mux.HandleFunc(route.method+" "+ship+route.name, r.serveShip(route))
		if route.boat {
			mux.HandleFunc(route.method+" "+ship+"crew/{name}/"+route.name, r.serveShip(route))
		}
	}
	mux.HandleFunc("/api/stations/{id}/ships/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
}

// serveShip answers a ship's route from the station that runs the ship.
func (r *Relay) serveShip(route shipRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		// The middleware lets a station token through, and a relayed call must not be relayed again.
		if r.StationOf != nil && r.StationOf(req) != "" {
			writeError(w, http.StatusForbidden, "a station can't reach a ship through another station")
			return
		}
		id, session, boat := req.PathValue("id"), req.PathValue("session"), req.PathValue("name")
		// "." and ".." survive escaping and would name another route.
		if session == "." || session == ".." {
			writeError(w, http.StatusNotFound, "ship not found")
			return
		}
		if boat == "." || boat == ".." {
			writeError(w, http.StatusNotFound, "crew boat not found")
			return
		}
		path, raw := "/ships/"+session, "/ships/"+url.PathEscape(session)
		if boat != "" {
			path, raw = path+"/crew/"+boat, raw+"/crew/"+url.PathEscape(boat)
		}
		path, raw = path+"/"+route.name, raw+"/"+route.name
		if id == r.Self {
			if r.Local == nil {
				writeError(w, http.StatusServiceUnavailable, cmp.Or(route.unready, "this station can't serve its ships yet"))
				return
			}
			own := req.Clone(req.Context())
			own.URL.Path, own.URL.RawPath = "/api"+path, "/api"+raw
			r.Local.ServeHTTP(w, own)
			return
		}
		var station *auth.PairedStation
		for _, s := range r.Stations.PairedStations() {
			if s.ID == id {
				station = &s
			}
		}
		if station == nil {
			writeError(w, http.StatusNotFound, "no such station")
			return
		}
		if station.Token == "" {
			writeError(w, http.StatusServiceUnavailable, station.Name+" hasn't finished joining")
			return
		}
		var body []byte
		if route.maxBody > 0 {
			var err error
			if body, err = io.ReadAll(http.MaxBytesReader(w, req.Body, route.maxBody)); err != nil {
				writeError(w, http.StatusRequestEntityTooLarge, "the request body could not be read: "+err.Error())
				return
			}
		}
		target := "/api/v1" + raw
		if req.URL.RawQuery != "" {
			target += "?" + req.URL.RawQuery
		}
		r.forward(w, req.Context(), *station, route, req.Method, target, body)
	}
}

func (r *Relay) forward(w http.ResponseWriter, ctx context.Context, station auth.PairedStation, route shipRoute, method, target string, body []byte) {
	timeout, fallback := r.Timeout, forwardTimeout
	if route.slow {
		timeout, fallback = r.AnswerTimeout, answerTimeout
	}
	if timeout == 0 {
		timeout = fallback
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fail := func(err error) {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, station.Name+" did not answer in time")
			return
		}
		writeError(w, http.StatusBadGateway, station.Name+" is offline")
	}
	out, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(station.URL, "/")+target, bytes.NewReader(body))
	if err != nil {
		fail(err)
		return
	}
	if len(body) > 0 {
		out.Header.Set("Content-Type", "application/json")
	}
	out.Header.Set("Authorization", "Bearer "+station.Token)
	resp, err := stationClient.Do(out)
	if err != nil {
		fail(err)
		return
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, route.maxAnswer+1))
	if err != nil {
		fail(err)
		return
	}
	// A 401 passed on would tell the browser it is signed out of this Admiral.
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		writeError(w, http.StatusBadGateway, station.Name+" refused this Admiral's token")
		return
	}
	// Cut JSON would read as a broken page, so an answer over the cap is refused whole.
	if int64(len(answer)) > route.maxAnswer {
		writeError(w, http.StatusBadGateway, station.Name+" answered with too much")
		return
	}
	// Never the station's content type: its answer is served from this Admiral's origin.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
