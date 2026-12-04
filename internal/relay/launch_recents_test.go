// A launch through a station's route that started a ship records that station as a recent one.
package relay_test

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/relay"
)

type recents struct {
	mu  sync.Mutex
	ids []string
	err error
}

func (r *recents) RecordLaunch(station string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, station)
	return r.err
}

func (r *recents) want(t *testing.T, when string, ids ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.ids, ids) {
		t.Errorf("%s, recorded launches on %q, want %q", when, r.ids, ids)
	}
}

// recordingBoard is a launch board whose own ship routes answer *status.
func recordingBoard(t *testing.T, b *station, l *links, status *int, set ...func(*relay.Relay)) (*board, *recents) {
	t.Helper()
	rs := &recents{}
	return launchBoard(t, b, l, append([]func(*relay.Relay){func(r *relay.Relay) {
		r.Recents = rs
		r.Local = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Test-Local", "yes")
			w.WriteHeader(*status)
			_, _ = io.WriteString(w, started)
		})
	}}, set...)...), rs
}

func TestARecentLaunchOnAPairedStationIsRecorded(t *testing.T) {
	t.Parallel()
	status := http.StatusCreated
	bd, rs := recordingBoard(t, launched(t), linkedToBarnacle(), &status)
	rec := bd.launch(t, nil)
	if rec.Code != http.StatusCreated || rec.Body.String() != started {
		t.Errorf("answered %d %.200s, want the station's 201 and ship", rec.Code, rec.Body)
	}
	rs.want(t, "after the station started the ship", bID)
}

func TestARecentLaunchOnThisStationIsRecordedAndAnsweredUnchanged(t *testing.T) {
	t.Parallel()
	status := http.StatusCreated
	bd, rs := recordingBoard(t, launched(t), &links{}, &status)
	rec := bd.send(t, http.MethodPost, launchPath(selfID), launchBody(t, nil))
	if rec.Code != http.StatusCreated || rec.Body.String() != started || rec.Header().Get("X-Test-Local") != "yes" {
		t.Errorf("answered %d %v %.200s, want the local route's own answer", rec.Code, rec.Header(), rec.Body)
	}
	rs.want(t, "after this station started the ship", selfID)
}

func TestARecentLaunchIsRecordedWhenOnlyItsLinkFailed(t *testing.T) {
	t.Parallel()
	status := http.StatusCreated
	bd, rs := recordingBoard(t, launched(t), &links{fail: "could not save the links"}, &status)
	if rec := bd.launch(t, map[string]any{"station_fleet": "gamma", "link": true}); rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201: the ship runs", rec.Code, rec.Body)
	}
	rs.want(t, "after a launch whose link failed", bID)
}

func TestARecentLaunchThatCannotBeRecordedIsStillAnsweredAsStarted(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{"on a paired station": bID, "on this station": selfID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status := http.StatusCreated
			bd, rs := recordingBoard(t, launched(t), linkedToBarnacle(), &status)
			rs.err = errors.New("could not save the recent stations")
			rec := bd.send(t, http.MethodPost, launchPath(target), launchBody(t, nil))
			if rec.Code != http.StatusCreated || rec.Body.String() != started {
				t.Errorf("answered %d %.200s, want the 201 and ship unchanged", rec.Code, rec.Body)
			}
			rs.want(t, "after a record that failed", target)
		})
	}
}

// Each case ends with a launch that does start, so only that one may be on record.
func TestARecentLaunchIsNotRecordedUnlessAShipStarted(t *testing.T) {
	t.Parallel()
	refusal := `{"error":"no such directory"}`
	for name, c := range map[string]struct {
		station func(*testing.T) *station
		local   int
		target  string
		links   *links
		header  []string
		status  int
	}{
		"refused here for want of a link":  {station: launched, links: &links{}, target: bID, status: http.StatusConflict},
		"from a station":                   {station: launched, target: bID, header: []string{"X-Test-Station", aID}, status: http.StatusForbidden},
		"from a station to this one":       {station: launched, target: selfID, header: []string{"X-Test-Station", aID}, status: http.StatusForbidden},
		"to an unknown station":            {station: launched, target: strings.Repeat("9", 32), status: http.StatusNotFound},
		"refused by the station":           {station: answering(http.StatusBadRequest, refusal), target: bID, status: http.StatusBadRequest},
		"a station that refuses the token": {station: answering(http.StatusUnauthorized, refusal), target: bID, status: http.StatusBadGateway},
		"a station's 200":                  {station: answering(http.StatusOK, started), target: bID, status: http.StatusOK},
		"refused by this station":          {station: launched, local: http.StatusBadRequest, target: selfID, status: http.StatusBadRequest},
		"this station's 200":               {station: launched, local: http.StatusOK, target: selfID, status: http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := c.links
			if l == nil {
				l = linkedToBarnacle()
			}
			status := c.local
			bd, rs := recordingBoard(t, c.station(t), l, &status)
			rec := bd.send(t, http.MethodPost, launchPath(c.target), launchBody(t, nil), c.header...)
			if rec.Code != c.status {
				t.Fatalf("answered %d %.200s, want %d", rec.Code, rec.Body, c.status)
			}
			rs.want(t, "after no ship started")
			status = http.StatusCreated
			bd.send(t, http.MethodPost, launchPath(selfID), launchBody(t, nil))
			rs.want(t, "after the launch that did start", selfID)
		})
	}
}

func answering(status int, body string) func(*testing.T) *station {
	return func(t *testing.T) *station {
		t.Helper()
		return newStation(t, answers(status, "application/json", body))
	}
}

func TestARecentLaunchThatTimesOutIsNotRecorded(t *testing.T) {
	t.Parallel()
	status := http.StatusCreated
	b := hangs(t)
	bd, rs := recordingBoard(t, b, linkedToBarnacle(), &status,
		func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
	wantError(t, bd.launch(t, nil), http.StatusGatewayTimeout)
	rs.want(t, "after a launch that timed out")
	bd.send(t, http.MethodPost, launchPath(selfID), launchBody(t, nil))
	rs.want(t, "after the launch that did start", selfID)
}

func TestOnlyTheLaunchRouteRecordsARecentStation(t *testing.T) {
	t.Parallel()
	status := http.StatusCreated
	bd, rs := recordingBoard(t, launched(t), &links{}, &status)
	if rec := bd.send(t, http.MethodPost, shipRoute(selfID, "messages"), `{"text":"ahoy"}`); rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the local route's 201", rec.Code, rec.Body)
	}
	rs.want(t, "after a message to a ship")
	bd.send(t, http.MethodPost, launchPath(selfID), launchBody(t, nil))
	rs.want(t, "after a launch", selfID)
}
