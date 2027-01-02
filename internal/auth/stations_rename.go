package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/station"
)

// Sent by the station a rename was made on, to every other.
const kindName = "station-name"

type nameChange struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Self is this Mac's station identity as it is now.
func (a *Auth) Self() station.Identity {
	a.selfMu.RLock()
	defer a.selfMu.RUnlock()
	return a.self
}

// saveName saves a station's new name and reports whether that changed it; an id this Mac doesn't hold changes nothing.
// Callers hold nameMu.
func (a *Auth) saveName(id, name string) (changed bool, err error) {
	if self := a.Self(); id == self.ID {
		if err := station.SetName(a.home, name); err != nil {
			return false, err
		}
		a.selfMu.Lock()
		defer a.selfMu.Unlock()
		a.self.Name = name
		return self.Name != name, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.station(id)
	if old == nil {
		return false, nil
	}
	rec := *old
	rec.Name = name
	list := slices.Clone(a.stations)
	list[slices.Index(list, old)] = &rec
	if err := a.setStations(list); err != nil {
		return false, err
	}
	return old.Name != name, nil
}

// rename is saveName, telling what lists the stations when a name changed.
func (a *Auth) rename(id, name string) error {
	changed, err := a.saveName(id, name)
	if changed {
		a.stationsChanged()
	}
	return err
}

// sameName is how two stations' names are compared.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

// nameClash reports whether the group holds the station, and whether another of it has the name.
func (a *Auth) nameClash(id, name string) (held, taken bool) {
	self := a.Self()
	a.mu.Lock()
	defer a.mu.Unlock()
	held = id == self.ID
	taken = id != self.ID && sameName(self.Name, name)
	for _, s := range a.stations {
		if s.ID == id {
			held = true
		} else if sameName(s.Name, name) {
			taken = true
		}
	}
	return held, taken
}

func (a *Auth) serveRenameStation(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	// A station's rename arrives as a change, so its queue keeps the order.
	if _, ok := StationID(r); ok {
		fail(http.StatusForbidden, "a station sends a rename as a change")
		return
	}
	var body struct{ Name string }
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	c := nameChange{r.PathValue("id"), cleanName(body.Name)}
	if err != nil || c.Name == "" {
		fail(http.StatusBadRequest, `expected {"name": "…"}`)
		return
	}
	// Held through the spread, so changes queue in the order they were saved.
	a.nameMu.Lock()
	defer a.nameMu.Unlock()
	switch held, taken := a.nameClash(c.ID, c.Name); {
	case !held:
		fail(http.StatusNotFound, "no such station")
	case taken:
		fail(http.StatusConflict, "another station is already named "+c.Name)
	case a.rename(c.ID, c.Name) != nil:
		fail(http.StatusInternalServerError, "could not save the name")
	case a.Spread(kindName, c) != nil:
		fail(http.StatusInternalServerError, "renamed here, but could not queue the news for the group; rename it again")
	default:
		writeJSON(w, http.StatusOK, c)
	}
}

// An unusable payload is dropped, since an error would hold up every later change from the sender.
func (a *Auth) applyName(_ context.Context, _ string, payload json.RawMessage) error {
	var c nameChange
	if json.Unmarshal(payload, &c) != nil {
		return nil
	}
	if c.Name = cleanName(c.Name); c.Name == "" {
		return nil
	}
	a.nameMu.Lock()
	defer a.nameMu.Unlock()
	return a.rename(c.ID, c.Name)
}
