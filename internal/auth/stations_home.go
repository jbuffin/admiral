package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/station"
)

// The home station is one value the whole group shares; the config file only mirrors it.
const homeFile = "station-home.json"

const kindHome = "station-home"

// ErrMirrorConflict is what the mirror writer returns when the config file can't take the write.
var ErrMirrorConflict = errors.New("the config file can't be written")

// homeSet is versioned and tie-broken as linkSet is.
type homeSet struct {
	Version uint64 `json:"version"`
	Station string `json:"station"`
	Home    string `json:"home"` // "" when unset
}

func (s homeSet) newerThan(o homeSet) bool {
	return s.Version > o.Version || s.Version == o.Version && s.Station > o.Station
}

func (s homeSet) valid() bool {
	return s.Version <= maxSetVersion && (s.Home == "" || station.ValidID(s.Home))
}

// WithHomeMirror gives the config file's copy of the home station: read returns it, write replaces it, "" for unset.
func WithHomeMirror(read func() string, write func(stationID string) error) Option {
	return func(a *Auth) { a.readMirror, a.writeMirror = read, write }
}

// WithConfigView gives the body a changed home station answers with.
func WithConfigView(view func() any) Option { return func(a *Auth) { a.configView = view } }

func (a *Auth) loadHome() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, homeFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &a.homeStation)
}

func (a *Auth) currentHome() homeSet {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.homeStation
}

// saveHome keeps the new set only when it reached the disk. Callers hold homeMu.
func (a *Auth) saveHome(s homeSet) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.writeStore(homeFile, s); err != nil {
		return err
	}
	a.homeStation = s
	return nil
}

// Callers hold homeMu, never mu.
func (a *Auth) mirrorHome(home string) error {
	if a.writeMirror == nil {
		return nil
	}
	return a.writeMirror(home)
}

// A mirror that can't be written catches up at the next set or start.
func (a *Auth) mirrorOrLog(home string) {
	if err := a.mirrorHome(home); err != nil {
		logHome("write it to the config file", err)
	}
}

func logHome(what string, err error) {
	fmt.Fprintf(os.Stderr, "admiral: home station: could not %s: %v\n", what, err)
}

// syncMirror overwrites a config file that differs from the group's value, such as one edited by hand.
func (a *Auth) syncMirror() {
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	if home := a.currentHome().Home; a.readMirror != nil && a.readMirror() != home {
		a.mirrorOrLog(home)
	}
}

func (a *Auth) serveHomeStation(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, reason string) { writeJSON(w, status, map[string]string{"error": reason}) }
	// A station's set arrives as a change, so its queue keeps the order.
	if _, ok := StationID(r); ok {
		fail(http.StatusForbidden, "a station sends the home station as a change")
		return
	}
	var body struct{ Station *string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil || body.Station == nil {
		fail(http.StatusBadRequest, `expected {"station": "<id>"}, or "" to clear`)
		return
	}
	if status, reason := a.setHome(*body.Station); reason != "" {
		fail(status, reason)
		return
	}
	var view any
	if a.configView != nil {
		view = a.configView()
	}
	writeJSON(w, http.StatusOK, view)
}

// setHome writes the config file before the store, so a refused write changes nothing. A refusal has a reason.
func (a *Auth) setHome(home string) (status int, reason string) {
	own := a.Self().ID
	// Held through the spread, so sets queue in the order they were saved, and a removal's clear sees this one.
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	a.mu.Lock()
	known := home == "" || home == own || a.station(home) != nil
	a.mu.Unlock()
	if !known {
		return http.StatusUnprocessableEntity, "no such station"
	}
	set := a.currentHome()
	old := set.Home
	if a.readMirror != nil {
		old = a.readMirror()
	}
	if err := a.mirrorHome(home); errors.Is(err, ErrMirrorConflict) {
		return http.StatusConflict, err.Error()
	} else if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	next := homeSet{Version: set.Version + 1, Station: own, Home: home}
	if err := a.saveHome(next); err != nil {
		a.mirrorOrLog(old)
		return http.StatusInternalServerError, "could not save the home station"
	}
	if err := a.Spread(kindHome, next); err != nil {
		return http.StatusInternalServerError, "saved here, but could not queue the home station for the group"
	}
	return http.StatusOK, ""
}

// clearHomeOf unsets the home station when it is the one just removed. A failure is logged, never refused.
func (a *Auth) clearHomeOf(removed string) {
	own := a.Self().ID
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	set := a.currentHome()
	if set.Home != removed {
		return
	}
	next := homeSet{Version: set.Version + 1, Station: own}
	if err := a.saveHome(next); err != nil {
		logHome("save the clear", err)
		return
	}
	a.mirrorOrLog("")
	if err := a.Spread(kindHome, next); err != nil {
		logHome("queue the clear for the group", err)
	}
}

// forgetHome drops the set of an earlier pairing, as forgetRecents does.
func (a *Auth) forgetHome() error {
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	if err := a.saveHome(homeSet{}); err != nil {
		return err
	}
	a.mirrorOrLog("")
	return nil
}

// sendHome gives a station that was just added the group's set.
func (a *Auth) sendHome(stationID string) error {
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	return a.SendChange(stationID, kindHome, a.currentHome())
}

// applyHome checks shape, not membership, and drops an unusable payload as applyRecents does.
func (a *Auth) applyHome(_ context.Context, _ string, payload json.RawMessage) error {
	var got homeSet
	if json.Unmarshal(payload, &got) != nil || !got.valid() {
		return nil
	}
	a.homeMu.Lock()
	defer a.homeMu.Unlock()
	if !got.newerThan(a.currentHome()) {
		return nil
	}
	if err := a.saveHome(got); err != nil {
		return err
	}
	// An error here would hold up every later change from the sender.
	a.mirrorOrLog(got.Home)
	return nil
}
