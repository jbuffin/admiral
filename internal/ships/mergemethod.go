package ships

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/moor"
)

// serveMergeMethod saves the merge method of a moored ship's repository for its fleet, after reading what GitHub allows now.
func (s *Service) serveMergeMethod(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var body struct {
		Method *string `json:"method"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON with method as a string: "+err.Error())
		return
	}
	if body.Method == nil || *body.Method != "" && !config.ValidMergeMethod(*body.Method) {
		writeError(w, http.StatusBadRequest, `send method as "merge", "squash", "rebase" or "" for the repository's GitHub default`)
		return
	}
	method := *body.Method
	rec, ok := s.mooredRecord(session)
	if !ok {
		if _, live := s.find(session); live {
			writeError(w, http.StatusConflict, "ship "+session+" is not moored, and only a moored ship's repository has its merge method set")
			return
		}
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	repo, ok := repoOfPRs(rec.PRs)
	if !ok {
		writeError(w, http.StatusConflict, "ship "+session+" has no pull request, so it has no repository")
		return
	}
	var gh moor.GitHub
	if s.GitHub != nil {
		gh = s.GitHub(rec.Fleet)
	}
	if gh == nil || s.SaveMergeMethod == nil {
		writeError(w, http.StatusConflict, "the fleet has no GitHub source to read the repository's merge methods from")
		return
	}
	def, allowed, err := gh.DefaultMergeMethod(r.Context(), repo)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	rm := repoMethods{def: def, allowed: allowed}
	s.setMergeMethods(rec.Fleet, repo, rm)
	if method != "" && !slices.Contains(allowed, method) {
		writeError(w, http.StatusConflict, repo+" does not allow "+method+" merges; it allows "+strings.Join(allowed, ", "))
		return
	}
	if err := s.SaveMergeMethod(rec.Fleet, repo, method); err != nil {
		switch {
		case errors.Is(err, config.ErrConflict):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, config.ErrNoFleet):
			writeError(w, http.StatusConflict, "fleet "+rec.Fleet+" is not in the config")
		default:
			writeError(w, http.StatusInternalServerError, "cannot save the merge method: "+err.Error())
		}
		return
	}
	s.retryAutoMerges(rec.Fleet, repo)
	s.broadcast()
	writeJSON(w, http.StatusOK, map[string]any{
		"merge_method":         effectiveMethod(s.Launcher.Config(), rec.Fleet, repo, rm),
		"merge_methods":        allowed,
		"merge_method_default": def,
	})
}
