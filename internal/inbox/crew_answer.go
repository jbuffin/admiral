package inbox

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// crewRefusedError is a crew answer that can't be applied as the item stands, with nothing written. Note is the id of
// the first proposed note that doesn't fit.
type crewRefusedError struct {
	Msg, Note string
}

func (e *crewRefusedError) Error() string { return e.Msg }

type crewNoteAnswer struct {
	Decision string `json:"decision"`
	Note     string `json:"note,omitempty"`
}

var crewVerb = map[string]string{"keep": "kept", "edit": "edited", "drop": "dropped", "remove": "removed", "replace": "replaced", "undo": "undone"}

func (s *Service) crewFleet(o CrewObject) (FleetInfo, error) {
	if s.Fleet != nil {
		if f, ok := s.Fleet(o.Fleet); ok && f.Key != "" {
			return f, nil
		}
	}
	return FleetInfo{}, &crewRefusedError{Msg: "fleet " + o.Fleet + " is no longer configured; nothing was changed"}
}

func noteLine(o CrewObject, n CrewNote) string {
	from := originOf(o, n)
	return "- " + from.RunDate + " (" + from.Ship + "): " + n.Note
}

func writeOf(o CrewObject, n CrewNote) crewapi.NoteWrite {
	w := crewapi.NoteWrite{Member: n.Member, Line: noteLine(o, n)}
	if n.Scope == "repo" {
		w.Repo = n.Repo
	}
	if n.Replaces != nil {
		w.Replaces = *n.Replaces
	}
	return w
}

func notesRecord(it Item, o CrewObject, n CrewNote, decision string) outcomes.Record {
	return outcomes.Record{Ship: o.Ship, Event: "crew_note_" + crewVerb[decision], Fields: map[string]any{"item": it.ID, "kind": KindCrewNotes, "note": n.ID, "member": n.Member, "scope": n.Scope}}
}

// writeRefusal says which proposed note a refused write belongs to.
func writeRefusal(err error, ids []string) error {
	var refused *crewapi.NoteRefusedError
	if errors.As(err, &refused) && refused.Index < len(ids) {
		return &crewRefusedError{Msg: "note " + ids[refused.Index] + ": " + refused.Error() + "; nothing was changed. Drop it or edit its scope.", Note: ids[refused.Index]}
	}
	return err
}

// carryOver moves an answered item's processing proposals to the fleet's open item. The answer is already written, so a
// failure is only logged.
func (s *Service) carryOver(fleet FleetInfo, from Item, notes []CrewNote) {
	defer s.KickCrewCheck()
	defer s.drainOverflow(fleet.Key, true)
	o, _ := from.CrewObject()
	if _, err := mergeCrewNotes(s.Home, fleet, s.now, crewMerge{notes: sourced(from.ID, o, notes)}); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: fleet %s: %d processing crew notes were not carried over: %v\n", fleet.Key, len(notes), err)
	}
}

// sourced gives each row that names no run, as a row of a per-run item does, the run of the item it leaves, since a new
// item takes its ship and date from its first row.
func sourced(itemID string, o CrewObject, notes []CrewNote) []CrewNote {
	for i := range notes {
		if len(notes[i].Sources) == 0 {
			notes[i].Sources = []NoteSource{{Run: strings.TrimPrefix(itemID, "crew-notes-"), Ship: o.Ship, RunDate: o.RunDate}}
		}
	}
	return notes
}

// AnswerCrewMember keeps or drops an ad hoc member. file_removed says whether the ad hoc file is gone. A removal asks
// for no configured fleet, since it only discards: with the fleet gone the file is left where it is.
func (s *Service) AnswerCrewMember(id, decision string) (fileRemoved bool, err error) {
	return s.answerCrewMember(id, decision, true)
}

func (s *Service) answerCrewMember(id, decision string, needFleet bool) (fileRemoved bool, err error) {
	if decision != "keep" && decision != "drop" {
		return false, invalid("decision is keep or drop")
	}
	err = s.writeAnswered(AdmiralSession, id, KindCrewMember, func(it Item) (any, []outcomes.Record, error) {
		o, _ := it.CrewObject()
		fleet, ferr := s.crewFleet(o)
		if ferr != nil && (needFleet || decision == "keep") {
			return nil, nil, ferr
		}
		if decision == "keep" {
			var writes []crewapi.NoteWrite
			var ids []string
			for _, n := range o.Notes {
				writes, ids = append(writes, writeOf(o, n)), append(ids, n.ID)
			}
			var builtIns []string
			if s.BuiltIns != nil {
				builtIns = s.BuiltIns(fleet.Key)
			}
			removed, err := crewapi.KeepAdHoc(s.Home, fleet.Key, o.Member, o.Definition, builtIns, writes)
			var refused *crewapi.MemberRefusedError
			switch {
			case errors.As(err, &refused):
				return nil, nil, &crewRefusedError{Msg: refused.Msg + "; nothing was changed"}
			case err != nil:
				return nil, nil, writeRefusal(err, ids)
			}
			fileRemoved = removed
		} else if ferr == nil {
			removed, err := crewapi.DropAdHoc(s.Home, fleet.Key, o.Member, o.Definition)
			if err != nil {
				return nil, nil, err
			}
			fileRemoved = removed
		}
		file := struct {
			Version     int    `json:"version"`
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Answered    string `json:"answered"`
			Decision    string `json:"decision"`
			FileRemoved bool   `json:"file_removed"`
		}{1, id, KindCrewMember, time.Now().UTC().Format(time.RFC3339), decision, fileRemoved}
		return file, []outcomes.Record{{Ship: o.Ship, Event: "crew_member_" + crewVerb[decision], Fields: map[string]any{"item": id, "kind": KindCrewMember, "member": o.Member}}}, nil
	})
	if err == nil {
		s.Refresh()
	}
	return fileRemoved, err
}

// dropCrewNotes is Remove on a crew_notes item: every planned note dropped, which writes nothing and needs no configured
// fleet. Those still being planned move to the next item.
func (s *Service) dropCrewNotes(id string) error {
	var fleet FleetInfo
	var from Item
	var carried []CrewNote
	err := s.writeAnswered(AdmiralSession, id, KindCrewNotes, func(it Item) (any, []outcomes.Record, error) {
		from = it
		o, _ := it.CrewObject()
		answers := dismissedAnswers(o)
		var recs []outcomes.Record
		var ferr error
		if fleet, ferr = s.crewFleet(o); ferr != nil {
			fleet = FleetInfo{Key: o.Fleet, Name: o.Fleet}
		}
		// A failure the item has no room for leaves its scope working on disk; carried over, it would only fail again.
		entry, records := readQueueEntry(s.Home, o.Fleet, id), &changeRecords{home: s.Home}
		failed := map[NoteScope]bool{}
		for _, sc := range o.Scopes {
			failed[sc.noteScope()] = stuck(entry, records, o, sc) != ""
		}
		for _, n := range o.Notes {
			if o.unplanned(n) && !failed[scopeOf(n)] {
				carried = append(carried, n)
				continue
			}
			answers[n.ID] = crewNoteAnswer{Decision: "drop"}
			recs = append(recs, notesRecord(it, o, n, "drop"))
		}
		file := struct {
			Version  int                       `json:"version"`
			ID       string                    `json:"id"`
			Kind     string                    `json:"kind"`
			Answered string                    `json:"answered"`
			Notes    map[string]crewNoteAnswer `json:"notes"`
		}{1, id, KindCrewNotes, time.Now().UTC().Format(time.RFC3339), answers}
		return file, recs, nil
	})
	if err == nil {
		s.carryOver(fleet, from, carried)
		s.Refresh()
	}
	return err
}

// dismissedAnswers starts an answer file's notes with the ones dismissed before it, each a drop.
func dismissedAnswers(o CrewObject) map[string]crewNoteAnswer {
	answers := map[string]crewNoteAnswer{}
	for _, n := range o.Dismissed {
		answers[n.ID] = crewNoteAnswer{Decision: "drop"}
	}
	return answers
}

// closeCrewItem answers an item with nothing left on it. The caller holds answerMu and proposalMu.
func (s *Service) closeCrewItem(o CrewObject, id string, recs []outcomes.Record) error {
	return s.writeAnsweredLocked(AdmiralSession, id, KindCrewNotes, func(Item) (any, []outcomes.Record, error) {
		file := struct {
			Version  int                       `json:"version"`
			ID       string                    `json:"id"`
			Kind     string                    `json:"kind"`
			Answered string                    `json:"answered"`
			Notes    map[string]crewNoteAnswer `json:"notes"`
		}{1, id, KindCrewNotes, time.Now().UTC().Format(time.RFC3339), dismissedAnswers(o)}
		return file, recs, nil
	})
}

func (s *Service) serveCrewMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Decision string `json:"decision"`
	}
	if !decode(w, r, 1<<16, &req) {
		return
	}
	removed, err := s.AnswerCrewMember(id, req.Decision)
	if err != nil {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"answered": id, "file_removed": removed})
}
