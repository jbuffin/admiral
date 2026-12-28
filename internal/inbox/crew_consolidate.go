package inbox

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// KindConsolidation is an item proposing changes to a fleet's saved crew notes.
const KindConsolidation = "consolidation"

const (
	changeMerge  = "merge"
	changeRemove = "remove"
	changeReword = "reword"
)

// Where a change came from.
const (
	sourceText  = "text"
	sourceJudge = "judge"
)

// consolidation is the consolidation object of an item. Processing lists the scopes the judge has yet to look at, and
// Judged says that it gave a usable reply on every one.
type consolidation struct {
	Fleet      string       `json:"fleet"`
	Judged     bool         `json:"judged"`
	Processing []NoteScope  `json:"processing,omitempty"`
	Changes    []noteChange `json:"changes"`
}

// noteChange is one proposed change to a scope. Lines are saved lines without the dash, in their order in the file, and
// Note is the new fact, empty for a removal. Source is text or judge.
type noteChange struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	NoteScope
	Lines  []string `json:"lines"`
	Note   string   `json:"note"`
	Source string   `json:"source"`
}

func (it Item) consolidation() (consolidation, bool) {
	var c consolidation
	if it.Kind != KindConsolidation {
		return c, false
	}
	return c, json.Unmarshal(it.fields[it.Kind], &c) == nil && c.Fleet != ""
}

// engineerLine is the saved line that holds a fact in the engineer's words; ok says that it would load.
func engineerLine(date, fact string) (line string, ok bool) {
	line = "- " + date + " (engineer): " + fact
	return line, fact != "" && utf8.RuneCountInString(fact) <= maxNoteChars && crew.ValidNote(line)
}

// consolidationDecision is the engineer's answer to one change; Note is the new fact of an edit.
type consolidationDecision struct {
	Decision string  `json:"decision"`
	Note     *string `json:"note,omitempty"`
}

// consolidationWrites checks the decisions and gives the writes that make the kept and edited changes.
func (s *Service) consolidationWrites(c consolidation, decisions map[string]consolidationDecision) ([]crewapi.NoteWrite, error) {
	if len(c.Processing) > 0 {
		return nil, invalid("the item is still processing, so it takes no answer yet")
	}
	today := s.now().UTC().Format(time.DateOnly)
	type savedLine struct {
		NoteScope
		line string
	}
	named := map[savedLine]string{}
	known := map[string]bool{}
	var removals, rewrites []crewapi.NoteWrite
	var rewriting []string // the change id of each rewrite
	for _, change := range c.Changes {
		known[change.ID] = true
		if len(change.Lines) == 0 || slices.ContainsFunc(change.Lines, func(l string) bool { return !crew.ValidNote("- " + l) }) {
			return nil, invalid("change %s: its lines are not note lines", change.ID)
		}
		for _, line := range change.Lines {
			key := savedLine{change.NoteScope, line}
			if other, ok := named[key]; ok && other != change.ID {
				return nil, invalid("changes %s and %s name the same line", other, change.ID)
			}
			named[key] = change.ID
		}
		d, ok := decisions[change.ID]
		if !ok {
			return nil, invalid("change %s has no decision", change.ID)
		}
		kept := earliest(change.Lines)
		var line string
		switch d.Decision {
		case "keep", "drop":
			if d.Note != nil {
				return nil, invalid("change %s is %s, so it takes no note", change.ID, d.Decision)
			}
			if d.Decision == "drop" {
				continue
			}
			usable := true
			switch {
			case change.Type == changeRemove:
			// A text match merges into a fact already saved, so the line stays the earliest run's.
			case change.Type == changeMerge && change.Source == sourceText:
				from, _, _ := strings.Cut(change.Lines[kept], "): ")
				line = "- " + from + "): " + change.Note
				usable = crew.ValidNote(line)
			case change.Type == changeMerge || change.Type == changeReword:
				line, usable = engineerLine(today, change.Note)
			default:
				return nil, invalid("change %s: %q is not a type of change", change.ID, change.Type)
			}
			if !usable {
				return nil, invalid("change %s: its note is not a note line; edit or drop it", change.ID)
			}
		case "edit":
			if change.Type == changeRemove {
				return nil, invalid("change %s is a removal, so it takes no edit", change.ID)
			}
			var note string
			if d.Note != nil {
				note = strings.TrimSpace(*d.Note)
			}
			var usable bool
			if line, usable = engineerLine(today, note); !usable {
				return nil, invalid("change %s: the note is one line of visible text, at most %d characters", change.ID, maxNoteChars)
			}
		default:
			return nil, invalid("change %s: %q is not keep, edit or drop", change.ID, d.Decision)
		}
		repo := ""
		if change.Scope == "repo" {
			repo = change.Repo
		}
		for i, old := range change.Lines {
			if line != "" && i == kept {
				rewrites = append(rewrites, crewapi.NoteWrite{Member: change.Member, Repo: repo, Line: line, Replaces: old})
				rewriting = append(rewriting, change.ID)
			} else {
				removals = append(removals, crewapi.NoteWrite{Member: change.Member, Repo: repo, Remove: old})
			}
		}
	}
	for id := range decisions {
		if !known[id] {
			return nil, invalid("the item has no change %q", id)
		}
	}
	// A rewrite to the fact another rewrite is still replacing would only take its line out, and the fact would be lost.
	for i, w := range rewrites {
		for j, other := range rewrites {
			if i != j && w.Member == other.Member && w.Repo == other.Repo && crew.NoteFact(w.Line) == crew.NoteFact(other.Replaces) {
				return nil, invalid("change %s: its new note is what change %s rewrites, so one fact would be lost; edit or drop one of them", rewriting[i], rewriting[j])
			}
		}
	}
	// A rewrite whose fact is already saved only takes its line out, so every removal goes first.
	return append(removals, rewrites...), nil
}

// answerConsolidation makes the kept and edited changes to the fleet's saved crew notes, all or none, then publishes the
// answer.
func (s *Service) answerConsolidation(id string, decisions map[string]consolidationDecision) error {
	err := s.writeAnswered(AdmiralSession, id, KindConsolidation, func(it Item) (any, []outcomes.Record, error) {
		c, _ := it.consolidation()
		writes, err := s.consolidationWrites(c, decisions)
		if err != nil {
			return nil, nil, err
		}
		fleet, err := s.crewFleet(CrewObject{Fleet: c.Fleet})
		if err != nil {
			return nil, nil, err
		}
		if len(writes) > 0 {
			err = crewapi.ApplyNotes(s.Home, fleet.Key, writes)
			var refused *crewapi.NoteRefusedError
			if errors.As(err, &refused) {
				return nil, nil, &crewRefusedError{Msg: "a saved note this item names has changed, so nothing was written; remove the item and consolidate again"}
			}
			if err != nil {
				return nil, nil, err
			}
		}
		file := struct {
			Version  int                              `json:"version"`
			ID       string                           `json:"id"`
			Kind     string                           `json:"kind"`
			Answered string                           `json:"answered"`
			Changes  map[string]consolidationDecision `json:"changes"`
		}{1, id, KindConsolidation, time.Now().UTC().Format(time.RFC3339), decisions}
		return file, []outcomes.Record{{Event: "answered", Fields: map[string]any{"item": id, "kind": KindConsolidation}}}, nil
	})
	if err == nil {
		s.Refresh()
	}
	return err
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

func (s *Service) serveConsolidation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Changes map[string]consolidationDecision `json:"changes"`
	}
	if !decode(w, r, 1<<20, &req) {
		return
	}
	respond(w, AdmiralSession, id, ReviewResult{}, s.answerConsolidation(id, req.Changes))
}

// earliest is the place of the line with the earliest date, the first in the file on a tie.
func earliest(lines []string) int {
	at := 0
	for i, l := range lines {
		if l[:len(time.DateOnly)] < lines[at][:len(time.DateOnly)] {
			at = i
		}
	}
	return at
}
