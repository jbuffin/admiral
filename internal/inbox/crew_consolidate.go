package inbox

import (
	"encoding/json"
	"net/http"
)

// An older Admiral's consolidation items stay readable only so that startup can close them.
const kindConsolidation = "consolidation"

type consolidation struct {
	Fleet string `json:"fleet"`
}

func (it Item) consolidation() (consolidation, bool) {
	var c consolidation
	if it.Kind != kindConsolidation {
		return c, false
	}
	return c, json.Unmarshal(it.fields[it.Kind], &c) == nil && c.Fleet != ""
}

func (s *Service) serveConsolidate(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("fleet")
	var fleet FleetInfo
	ok := false
	if s.Fleet != nil {
		fleet, ok = s.Fleet(key)
	}
	if !ok || fleet.Key == "" {
		writeError(w, http.StatusNotFound, "no fleet "+key)
		return
	}
	id, changes, err := s.tidy(fleet)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if id != "" {
		s.Refresh()
		s.KickCrewCheck()
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "changes": changes})
}
