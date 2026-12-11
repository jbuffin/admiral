package inbox

import "net/http"

// KindConsolidation is an item proposing changes to a fleet's saved crew notes.
const KindConsolidation = "consolidation"

func (s *Service) serveConsolidate(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotImplemented, "not implemented")
}

func (s *Service) serveConsolidation(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotImplemented, "not implemented")
}
