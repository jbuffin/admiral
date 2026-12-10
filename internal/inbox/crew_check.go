package inbox

import (
	"path/filepath"
	"slices"
	"sort"

	"github.com/jbuffin/admiral/internal/crew"
)

const (
	checkCovered   = "covered"
	checkDuplicate = "duplicate"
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

type waitingNote struct{ item, text string }

func scopeOf(n CrewNote) NoteScope { return NoteScope{n.Member, n.Scope, n.Repo} }

func keyOf(n CrewNote) noteKey { return noteKey{scopeOf(n), crew.NormalizeFact(n.Note)} }

// checkNotes labels each note that a saved note or another waiting item of the fleet already says, and returns the
// scopes that keeping every note would take past the cap.
func checkNotes(home, fleetKey, itemID string, notes []CrewNote) (overCap []NoteScope) {
	memory := filepath.Join(home, "fleets", fleetKey, "crew", "memory")
	waiting := waitingNotes(home, fleetKey, itemID)
	count := map[NoteScope]int{}
	for i := range notes {
		n := &notes[i]
		scope, key := scopeOf(*n), keyOf(*n)
		var ignored []crew.Diagnostic
		saved, repos := crew.MemberNotes(memory, n.Member, &ignored)
		if n.Scope == "repo" {
			saved = repos[n.Repo]
		}
		if at := slices.IndexFunc(saved, func(line string) bool { return crew.NormalizeFact(crew.NoteFact(line)) == key.fact }); at >= 0 {
			n.Check, n.CheckRef = checkCovered, saved[at]
		} else if w, ok := waiting[key]; ok {
			n.Check, n.CheckRef, n.CheckItem = checkDuplicate, w.text, w.item
		}
		// A replacement takes a line's place, and the apply step skips only a fact saved exactly as written.
		if n.Replaces != nil || slices.ContainsFunc(saved, func(line string) bool { return crew.NoteFact(line) == n.Note }) {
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

// waitingNotes is what the fleet's unanswered crew notes items other than itemID propose; the oldest item wins.
func waitingNotes(home, fleetKey, itemID string) map[noteKey]waitingNote {
	out := map[noteKey]waitingNote{}
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return out
	}
	defer dir.Close()
	items := scanShip(dir, AdmiralSession)
	sort.Slice(items, func(i, j int) bool { return before(items[i], items[j]) })
	for _, it := range items {
		o, ok := it.CrewObject()
		if !ok || it.Kind != KindCrewNotes || it.ID == itemID || o.Fleet != fleetKey {
			continue
		}
		for _, n := range o.Notes {
			if _, seen := out[keyOf(n)]; !seen {
				out[keyOf(n)] = waitingNote{it.ID, n.Note}
			}
		}
	}
	return out
}
