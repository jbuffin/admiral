package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/station"
)

const linksFile = "station-links.json"

// Caps links and recent stations: no run of edits reaches it, so a received set can't make a local one wrap to 0.
const maxSetVersion = 1 << 62

// Carries the whole set, so members converge whatever order edits arrive in.
const kindLinks = "station-links"

type fleetRef struct {
	Station string `json:"station"`
	Fleet   string `json:"fleet"`
}

type fleetLink struct {
	ID     string     `json:"id"`
	Fleets []fleetRef `json:"fleets"`
}

// linkSet is the group's links. Each edit raises Version, and joining from no group resets it to 0; Station wrote the last edit and breaks a tie.
type linkSet struct {
	Version uint64      `json:"version"`
	Station string      `json:"station"`
	Links   []fleetLink `json:"links"`
}

func (s linkSet) newerThan(o linkSet) bool {
	return s.Version > o.Version || s.Version == o.Version && s.Station > o.Station
}

// valid reports whether no link holds two fleets of a station, and no fleet is in two links.
func (s linkSet) valid() bool {
	if s.Version > maxSetVersion {
		return false
	}
	ids, taken := map[string]bool{}, map[fleetRef]bool{}
	for _, l := range s.Links {
		if l.ID == "" || ids[l.ID] || len(l.Fleets) < 2 {
			return false
		}
		ids[l.ID] = true
		stations := map[string]bool{}
		for _, f := range l.Fleets {
			if !station.ValidID(f.Station) || f.Fleet == "" || stations[f.Station] || taken[f] {
				return false
			}
			stations[f.Station], taken[f] = true, true
		}
	}
	return true
}

func (a *Auth) loadLinks() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, linksFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &a.links)
}

// currentLinks is the set as it is now; its slices are replaced, never changed in place.
func (a *Auth) currentLinks() linkSet {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.links
}

// setLinks keeps the new set only when it reached the disk. Callers hold linksMu.
func (a *Auth) setLinks(s linkSet) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.writeStore(linksFile, s); err != nil {
		return err
	}
	a.links = s
	return nil
}

// refuseLink is why these fleets can't be a link beside the others, with the status to answer.
func (a *Auth) refuseLink(fleets []fleetRef, others []fleetLink) (int, string) {
	if len(fleets) < 2 {
		return http.StatusBadRequest, "a link needs fleets on at least two stations"
	}
	self, own := a.Self().ID, a.ownSummary().Fleets
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := map[string]bool{}
	for _, f := range fleets {
		if seen[f.Station] {
			return http.StatusBadRequest, "a link holds one fleet per station"
		}
		seen[f.Station] = true
		known := own
		if f.Station != self {
			rec := a.station(f.Station)
			if rec == nil {
				return http.StatusNotFound, "no such station"
			}
			known = rec.Fleets
		}
		// An empty list for another station may only mean its fleets were never read.
		lacks := !slices.ContainsFunc(known, func(s FleetSummary) bool { return s.Key == f.Fleet })
		if f.Fleet == "" || lacks && (f.Station == self || len(known) > 0) {
			return http.StatusNotFound, "that station has no fleet " + f.Fleet
		}
		if slices.ContainsFunc(others, func(l fleetLink) bool { return slices.Contains(l.Fleets, f) }) {
			return http.StatusConflict, "fleet " + f.Fleet + " is already in another link"
		}
	}
	return 0, ""
}

// FleetRef is one station's fleet in a link.
type FleetRef = fleetRef

// LinkedFleet is the link holding fleet on station, and its fleet on other, empty when it has none there.
func (a *Auth) LinkedFleet(station, fleet, other string) (member string, link []FleetRef, linked bool) {
	for _, l := range a.currentLinks().Links {
		if !slices.Contains(l.Fleets, fleetRef{station, fleet}) {
			continue
		}
		for _, f := range l.Fleets {
			if f.Station == other {
				member = f.Fleet
			}
		}
		return member, slices.Clone(l.Fleets), true
	}
	return "", nil, false
}

// joinLink is where a launch's fleets go: at is the link already holding fleets[0], -1 for a new one, and grown is that link's fleets with fleets[1] added, nil when it has it.
func (a *Auth) joinLink(links []fleetLink, fleets []FleetRef) (at int, grown []FleetRef, status int, why string) {
	at = slices.IndexFunc(links, func(l fleetLink) bool { return len(fleets) == 2 && slices.Contains(l.Fleets, fleets[0]) })
	if at < 0 {
		status, why = a.refuseLink(fleets, links)
		return at, nil, status, why
	}
	held := links[at].Fleets
	if slices.Contains(held, fleets[1]) {
		return at, nil, 0, ""
	}
	if slices.ContainsFunc(held, func(f fleetRef) bool { return f.Station == fleets[1].Station }) {
		return at, nil, http.StatusConflict, "the link already holds another fleet of that station"
	}
	// Only the two fleets are checked, so another member's deleted fleet blocks nothing.
	status, why = a.refuseLink(fleets, slices.Delete(slices.Clone(links), at, at+1))
	return at, append(slices.Clone(held), fleets[1]), status, why
}

// CheckLink is why a launch can't link these fleets, its own first, with the status to answer; why is empty when it can.
func (a *Auth) CheckLink(fleets []FleetRef) (status int, why string) {
	_, _, status, why = a.joinLink(a.currentLinks().Links, fleets)
	return status, why
}

// MakeLink links a launch's fleets, adding to the link that holds the first, and tells the group; why is empty when it did.
func (a *Auth) MakeLink(fleets []FleetRef) (id string, status int, why string) {
	// Held through the spread, so changes queue in the order they were saved.
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	set := a.currentLinks()
	at, grown, status, why := a.joinLink(set.Links, fleets)
	switch {
	case why != "":
		return "", status, why
	case at < 0:
		return a.appendLink(set, fleets)
	case grown == nil:
		return set.Links[at].ID, 0, ""
	}
	links := slices.Clone(set.Links)
	links[at].Fleets = grown
	status, why = a.saveLinks(set, links)
	return links[at].ID, status, why
}

// makeNewLink is a link made by hand, which never adds to one.
func (a *Auth) makeNewLink(fleets []fleetRef) (id string, status int, why string) {
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	set := a.currentLinks()
	if status, why := a.refuseLink(fleets, set.Links); why != "" {
		return "", status, why
	}
	return a.appendLink(set, fleets)
}

// appendLink saves fleets as a new link after set. Callers hold linksMu.
func (a *Auth) appendLink(set linkSet, fleets []fleetRef) (id string, status int, why string) {
	id, err := newToken()
	if err != nil {
		return "", http.StatusInternalServerError, "could not make a link id"
	}
	status, why = a.saveLinks(set, append(slices.Clone(set.Links), fleetLink{id, fleets}))
	return id, status, why
}

// saveLinks keeps links as the set after set and tells the group. Callers hold linksMu.
func (a *Auth) saveLinks(set linkSet, links []fleetLink) (status int, why string) {
	next := linkSet{Version: set.Version + 1, Station: a.Self().ID, Links: links}
	if err := a.setLinks(next); err != nil {
		return http.StatusInternalServerError, "could not save the links"
	}
	if err := a.Spread(kindLinks, next); err != nil {
		return http.StatusInternalServerError, "saved here, but could not queue the news for the group; the next change to any link sends it"
	}
	return 0, ""
}

// serveLink makes a link, or changes or removes the one the path names.
func (a *Auth) serveLink(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	// A station's links arrive as a change, so its queue keeps the order.
	if _, ok := StationID(r); ok {
		fail(http.StatusForbidden, "a station sends links as a change")
		return
	}
	var body struct{ Fleets []fleetRef }
	var badBody error
	if r.Method != http.MethodDelete {
		badBody = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
	}
	const wantBody = `expected {"fleets": [{"station": "…", "fleet": "…"}]}`
	if r.Method == http.MethodPost {
		if badBody != nil {
			fail(http.StatusBadRequest, wantBody)
			return
		}
		id, status, why := a.makeNewLink(body.Fleets)
		if why != "" {
			fail(status, why)
			return
		}
		writeJSON(w, http.StatusOK, fleetLink{id, body.Fleets})
		return
	}
	// Held through the spread, so changes queue in the order they were saved.
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	set := a.currentLinks()
	links := slices.Clone(set.Links)
	id := r.PathValue("id")
	i := slices.IndexFunc(links, func(l fleetLink) bool { return l.ID == id })
	if i < 0 {
		fail(http.StatusNotFound, "no such link")
		return
	}
	links = slices.Delete(links, i, i+1)
	link := fleetLink{id, body.Fleets}
	if r.Method != http.MethodDelete {
		if badBody != nil {
			fail(http.StatusBadRequest, wantBody)
			return
		}
		if status, why := a.refuseLink(link.Fleets, links); why != "" {
			fail(status, why)
			return
		}
		links = slices.Insert(links, i, link)
	}
	if status, why := a.saveLinks(set, links); why != "" {
		fail(status, why)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

// forgetLinks drops the set of an earlier pairing, whose higher version would outrank the group being joined.
func (a *Auth) forgetLinks() error {
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	return a.setLinks(linkSet{})
}

// sendLinks gives a station that was just added the group's set.
func (a *Auth) sendLinks(stationID string) error {
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	return a.SendChange(stationID, kindLinks, a.currentLinks())
}

// An unusable payload is dropped, since an error would hold up every later change from the sender.
func (a *Auth) applyLinks(_ context.Context, _ string, payload json.RawMessage) error {
	var got linkSet
	if json.Unmarshal(payload, &got) != nil || !got.valid() || !sendable(got) {
		return nil
	}
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	if !got.newerThan(a.currentLinks()) {
		return nil
	}
	return a.setLinks(got)
}
