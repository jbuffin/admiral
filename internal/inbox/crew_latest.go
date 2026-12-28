package inbox

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// latestChange is the fleet's newest accept that wrote something, while it can still be undone. An undone or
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
			return latest, false, err
		}
		if c.Changes > 0 && (!found || c.At.After(latest.At)) {
			latest, found = c, true
		}
	}
	return latest, found && latest.State == changeAccepted, nil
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
		out = map[string]any{"id": c.Item, "at": c.At, "changes": c.Changes}
	}
	writeJSON(w, http.StatusOK, map[string]any{"change": out})
}
