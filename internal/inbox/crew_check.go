package inbox

import (
	"maps"
	"path/filepath"
	"slices"
	"sort"

	"github.com/jbuffin/admiral/internal/crew"
)

const (
	checkProcessing = "processing"
	checkNotChecked = "not_checked"
	checkCovered    = "covered"
	checkDuplicate  = "duplicate"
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

type waitingNote struct{ item, text string }

func scopeOf(n CrewNote) NoteScope { return NoteScope{n.Member, n.Scope, n.Repo} }

func keyOf(n CrewNote) noteKey { return noteKey{scopeOf(n), crew.NormalizeFact(n.Note)} }

// checkNotes labels each note of item that a saved note or an older waiting item of the fleet already says, and returns
// the scopes that keeping every note would take past the cap.
func checkNotes(home, fleetKey string, item Item, notes []CrewNote) (overCap []NoteScope) {
	memory := filepath.Join(home, "fleets", fleetKey, "crew", "memory")
	waiting := waitingNotes(home, fleetKey, item)
	count := map[NoteScope]int{}
	planned := map[noteKey]bool{}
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

// recheck labels the notes against what is saved and waiting now. An earlier label stays while what it names is still
// there, so only new proposals and stale labels are left unlabeled for the judge.
func recheck(home, fleetKey string, item Item, notes []CrewNote) {
	fresh := slices.Clone(notes)
	for i := range fresh {
		fresh[i].Check, fresh[i].CheckRef, fresh[i].CheckItem = "", "", ""
	}
	checkNotes(home, fleetKey, item, fresh)
	waiting := slices.Collect(maps.Values(waitingNotes(home, fleetKey, item)))
	memory := filepath.Join(home, "fleets", fleetKey, "crew", "memory")
	for i, n := range notes {
		var stands bool
		switch n.Check {
		case checkNew, checkNotChecked:
			stands = true
		case checkCovered, checkExtends:
			var ignored []crew.Diagnostic
			saved, repos := crew.MemberNotes(memory, n.Member, &ignored)
			if n.Scope == "repo" {
				saved = repos[n.Repo]
			}
			stands = slices.Contains(saved, n.CheckRef)
		case checkDuplicate:
			stands = slices.Contains(waiting, waitingNote{n.CheckItem, n.CheckRef})
		}
		if fresh[i].Check != "" || !stands {
			notes[i] = fresh[i]
		}
	}
}

// waitingNotes is what the fleet's unanswered crew notes items older than item propose; the oldest wins.
func waitingNotes(home, fleetKey string, item Item) map[noteKey]waitingNote {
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
		if !ok || it.Kind != KindCrewNotes || !before(it, item) || o.Fleet != fleetKey {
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
