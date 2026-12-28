package inbox

import (
	"path/filepath"
	"slices"

	"github.com/jbuffin/admiral/internal/crew"
)

const (
	checkProcessing = "processing"
	checkNotChecked = "not_checked"
	checkCovered    = "covered"
	checkExtends    = "extends"
	checkNew        = "new"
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

// overCapScopes is the scopes that keeping every one of the notes would take past the cap.
func overCapScopes(home, fleetKey string, notes []CrewNote) (overCap []NoteScope) {
	count := map[NoteScope]int{}
	planned := map[noteKey]bool{}
	for _, n := range notes {
		scope := scopeOf(n)
		saved := savedNotes(home, fleetKey, scope)
		// The apply step skips only a fact saved or planned exactly as written, and a replacement takes a line's place.
		exact := noteKey{scope, n.Note}
		if planned[exact] || slices.ContainsFunc(saved, func(line string) bool { return crew.NoteFact(line) == n.Note }) {
			continue
		}
		planned[exact] = true
		if n.Replaces != nil {
			continue
		}
		if _, ok := count[scope]; !ok {
			count[scope] = len(saved)
		}
		if count[scope]++; count[scope] == crew.NoteCap+1 {
			overCap = append(overCap, scope)
		}
	}
	return overCap
}

func isProcessing(n CrewNote) bool { return n.Status == statusProcessing || n.Check == checkProcessing }

func savedNotes(home, fleetKey string, scope NoteScope) []string {
	return crew.SavedNotes(filepath.Join(home, "fleets", fleetKey, "crew", "memory"), scope.Member, scope.Repo)
}
