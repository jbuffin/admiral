package inbox

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// latestChange is the fleet's newest accept that wrote or dropped something, while it can still be undone. An undone or
// later accept replaces the ones before it, so they are never offered again.
func latestChange(home, fleetKey string) (latest crewChange, found bool, err error) {
	dir := filepath.Dir(changePath(home, fleetKey, "any"))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return latest, false, nil
	}
	if err != nil {
		return latest, false, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		c, err := readChange(filepath.Join(dir, e.Name()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "admiral: crew notes change record skipped: %v\n", err)
			continue
		}
		if (c.Changes > 0 || len(c.Notes) > 0) && (!found || c.At.After(latest.At)) {
			latest, found = c, true
		}
	}
	return latest, found && latest.State == changeAccepted, nil
}

// tidyStanding is where the fleet's tidy is: "checking", "failed", "ready" or "waiting" for room, and the item to open.
type tidyStanding struct {
	State string `json:"state"`
	Item  string `json:"item"`
}

// standingTidy is nil when nothing of a tidy is waiting, which only the server can say: the item may be gone before a
// page has seen it.
func (s *Service) standingTidy(fleetKey string) *tidyStanding {
	proposalMu.Lock() // an accept moves scopes from one item to the next
	defer proposalMu.Unlock()
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	records := &changeRecords{home: s.Home}
	found := map[string]string{}
	open := ""
	for _, it := range openCrewItems(s.Home) {
		o, _ := it.CrewObject()
		if o.Fleet != fleetKey {
			continue
		}
		open = it.ID
		entry := readQueueEntry(s.Home, o.Fleet, it.ID)
		for _, sc := range o.Scopes {
			switch {
			case !sc.Tidy && !sc.Tidied:
			case sc.State == scopeFailed || stuck(entry, records, o, sc) != "":
				found[scopeFailed] = it.ID
			case sc.State == scopeWorking:
				found["checking"] = it.ID
			default:
				found[scopeReady] = it.ID
			}
		}
	}
	if state, err := readCrewState(s.Home, fleetKey); err == nil && len(state.Tidies) > 0 {
		found["waiting"] = open
	}
	for _, state := range []string{"checking", scopeFailed, scopeReady, "waiting"} {
		if item, ok := found[state]; ok {
			return &tidyStanding{state, item}
		}
	}
	return nil
}

func (s *Service) serveLatestChange(w http.ResponseWriter, r *http.Request) {
	fleet, err := s.crewFleet(CrewObject{Fleet: r.PathValue("fleet")})
	if err != nil {
		writeError(w, http.StatusNotFound, "no fleet "+r.PathValue("fleet"))
		return
	}
	c, found, err := latestChange(s.Home, fleet.Key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var out any
	if found {
		change := map[string]any{"id": c.Item, "at": c.At, "changes": c.Changes, "proposals": len(c.Notes)}
		if c.Changes == 0 {
			change["left_out"] = len(c.Notes)
		}
		out = change
	}
	writeJSON(w, http.StatusOK, map[string]any{"change": out, "tidy": s.standingTidy(fleet.Key)})
}
