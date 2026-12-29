package inbox

import (
	"path/filepath"

	"github.com/jbuffin/admiral/internal/crew"
)

// NoteScope is one scope of a member's memory; Repo is empty for the fleet scope.
type NoteScope struct {
	Member string `json:"member"`
	Scope  string `json:"scope"`
	Repo   string `json:"repo,omitempty"`
}

type noteKey struct {
	scope NoteScope
	fact  string
}

func scopeOf(n CrewNote) NoteScope { return NoteScope{n.Member, n.Scope, n.Repo} }

func keyOf(n CrewNote) noteKey { return noteKey{scopeOf(n), crew.NormalizeFact(n.Note)} }

func savedNotes(home, fleetKey string, scope NoteScope) []string {
	return crew.SavedNotes(filepath.Join(home, "fleets", fleetKey, "crew", "memory"), scope.Member, scope.Repo)
}
