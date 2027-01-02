package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// StopAnswer is the engineer's answer to one stop of a ship another station runs.
type StopAnswer struct {
	StopID, Reason, Choice, Text string
}

// ErrStopMoved is an answer to a stop the ship no longer waits on; nothing was typed.
var ErrStopMoved = errors.New("the ship no longer waits on that stop")

// AnswerStop sends the answer to the station that runs the ship, once: a failure is never sent again.
// A failure names the station and says why.
func (r *Relay) AnswerStop(ctx context.Context, station, session string, a StopAnswer) error {
	w := &captured{header: http.Header{}}
	paired, ok := r.station(w, station)
	if !ok {
		return w.failure()
	}
	name, body := "answer", map[string]string{"card": "permission", "choice": a.Choice, "reason": a.Reason, "stop_id": a.StopID}
	if a.Reason == "stop" {
		name, body = "next", map[string]string{"stop_id": a.StopID, "text": a.Text}
		// A station from before next took stop_id ignores it, so its list has to show the stop still stands.
		switch shows, unknown := r.showsStop(station, session, a.StopID); {
		case unknown != "":
			return errors.New(paired.Name + " " + unknown)
		case !shows:
			return ErrStopMoved
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	route := shipRoutes[slices.IndexFunc(shipRoutes, func(route stationRoute) bool { return route.name == name })]
	status, _, answer, ok := r.call(w, ctx, paired, route, route.method, "/api/v1/ships/"+url.PathEscape(session)+"/"+name, raw)
	if !ok {
		return w.failure()
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return nil
	}
	var refusal struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(answer, &refusal)
	if status == http.StatusConflict && movedStop(session, refusal.Error) {
		return ErrStopMoved
	}
	_ = json.Unmarshal(namedRefusal(paired.Name, status, answer), &refusal)
	return errors.New(refusal.Error)
}

// movedStop reads a station's 409, which its answer routes also give for a prompt it cannot key.
func movedStop(session, why string) bool {
	return why == "ship "+session+" no longer waits on that stop" ||
		strings.HasPrefix(why, "that stop of ") && strings.HasSuffix(why, " is already answered or has moved on")
}

// showsStop says whether the station's whole list still has the ship waiting on the stop, unanswered.
// unknown says why the list can't tell.
func (r *Relay) showsStop(station, session, stopID string) (shows bool, unknown string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.feeds[station]
	if f == nil || f.offline {
		return false, "is offline"
	}
	if !f.shipsWhole {
		return false, "has not listed all its ships yet"
	}
	for _, raw := range f.ships {
		var sh struct {
			Session  string `json:"session"`
			StopID   string `json:"stop_id"`
			Answered *struct {
				StopID string `json:"stop_id"`
			} `json:"stop_answered"`
		}
		if json.Unmarshal(raw, &sh) == nil && sh.Session == session {
			return sh.StopID == stopID && (sh.Answered == nil || sh.Answered.StopID != stopID), ""
		}
	}
	return false, ""
}

// captured keeps the failure a call writes for a caller that is no browser.
type captured struct {
	header http.Header
	body   bytes.Buffer
}

func (c *captured) Header() http.Header         { return c.header }
func (c *captured) Write(b []byte) (int, error) { return c.body.Write(b) }
func (c *captured) WriteHeader(int)             {}

func (c *captured) failure() error {
	var f struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(c.body.Bytes(), &f)
	return errors.New(f.Error)
}
