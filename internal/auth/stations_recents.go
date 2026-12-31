package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/station"
)

// Recent launch stations are where the group's launches through a station's route went, newest first.
const recentsFile = "station-recents.json"

// The stations page shows two besides the home station, which may be one of the three.
const maxRecents = 3

// Carries the whole set, so members converge whatever order launches arrive in.
const kindRecents = "station-recents"

// recentSet is versioned and tie-broken as linkSet is.
type recentSet struct {
	Version  uint64   `json:"version"`
	Station  string   `json:"station"`
	Stations []string `json:"stations"`
}

func (s recentSet) newerThan(o recentSet) bool {
	return s.Version > o.Version || s.Version == o.Version && s.Station > o.Station
}

func (s recentSet) valid() bool {
	if s.Version > maxSetVersion || len(s.Stations) > maxRecents {
		return false
	}
	for i, id := range s.Stations {
		if !station.ValidID(id) || slices.Contains(s.Stations[:i], id) {
			return false
		}
	}
	return true
}

func (a *Auth) loadRecents() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, recentsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &a.recents)
}

// currentRecents is the set as it is now; its slice is replaced, never changed in place.
func (a *Auth) currentRecents() recentSet {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.recents
}

// setRecents keeps the new set only when it reached the disk. Callers hold recentsMu.
func (a *Auth) setRecents(s recentSet) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.writeStore(recentsFile, s); err != nil {
		return err
	}
	a.recents = s
	return nil
}

// RecordLaunch notes that a launch on that station just started, and tells the group.
func (a *Auth) RecordLaunch(stationID string) error {
	// Held through the spread, so launches queue in the order they were saved.
	a.recentsMu.Lock()
	defer a.recentsMu.Unlock()
	set := a.currentRecents()
	ids := []string{stationID}
	for _, id := range set.Stations {
		if id != stationID && len(ids) < maxRecents {
			ids = append(ids, id)
		}
	}
	next := recentSet{Version: set.Version + 1, Station: a.Self().ID, Stations: ids}
	if err := a.setRecents(next); err != nil {
		return fmt.Errorf("save the recent stations: %w", err)
	}
	if err := a.Spread(kindRecents, next); err != nil {
		return fmt.Errorf("queue the recent stations for the group: %w", err)
	}
	return nil
}

// listedRecents is the recent stations that are this one or still paired. Callers hold mu.
func (a *Auth) listedRecents(self string) []string {
	out := []string{}
	for _, id := range a.recents.Stations {
		if id == self || a.station(id) != nil {
			out = append(out, id)
		}
	}
	return out
}

// forgetRecents drops the set of an earlier pairing, whose higher version would outrank the group being joined.
func (a *Auth) forgetRecents() error {
	a.recentsMu.Lock()
	defer a.recentsMu.Unlock()
	return a.setRecents(recentSet{})
}

// sendRecents gives a station that was just added the group's set.
func (a *Auth) sendRecents(stationID string) error {
	a.recentsMu.Lock()
	defer a.recentsMu.Unlock()
	return a.SendChange(stationID, kindRecents, a.currentRecents())
}

// An unusable payload is dropped, since an error would hold up every later change from the sender.
func (a *Auth) applyRecents(_ context.Context, _ string, payload json.RawMessage) error {
	var got recentSet
	if json.Unmarshal(payload, &got) != nil || !got.valid() || !sendable(got) {
		return nil
	}
	a.recentsMu.Lock()
	defer a.recentsMu.Unlock()
	if !got.newerThan(a.currentRecents()) {
		return nil
	}
	return a.setRecents(got)
}
