package inbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// crewRefusedError is a crew answer that can't be applied as the item stands, with nothing written. Note is the id of
// the first proposed note that doesn't fit, or Saved the index of the first saved change whose line is gone.
type crewRefusedError struct {
	Msg, Note string
	Saved     *int
	OverCap   []overScope
}

// overScope is a scope the answer would take past the cap, by Over notes.
type overScope struct {
	NoteScope
	Over int `json:"over"`
}

func (e *crewRefusedError) Error() string { return e.Msg }

// CrewNoteDecision is one note's answer. Replaces tells an absent field (the proposal's value stays) from null (no line is replaced).
type CrewNoteDecision struct {
	Decision string          `json:"decision"`
	Note     *string         `json:"note,omitempty"`
	Scope    *string         `json:"scope,omitempty"`
	Repo     *string         `json:"repo,omitempty"`
	Replaces json.RawMessage `json:"replaces,omitempty"`
}

// SavedNoteChange takes a saved line, given without its dash, out of a scope, or puts the engineer's note in its place.
type SavedNoteChange struct {
	Member   string  `json:"member"`
	Scope    string  `json:"scope"`
	Repo     string  `json:"repo,omitempty"`
	Line     string  `json:"line"`
	Decision string  `json:"decision"`
	Note     *string `json:"note,omitempty"`
}

type CrewNotesRequest struct {
	Notes map[string]CrewNoteDecision `json:"notes"`
	Saved []SavedNoteChange           `json:"saved,omitempty"`
}

type crewNoteAnswer struct {
	Decision string `json:"decision"`
	Note     string `json:"note,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Repo     string `json:"repo,omitempty"`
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

// edited is the note the engineer's edit leaves, held to the rules a report's note is.
func edited(o CrewObject, n CrewNote, d CrewNoteDecision) (CrewNote, error) {
	if d.Note != nil {
		n.Note = strings.TrimSpace(*d.Note)
	}
	if d.Scope != nil {
		n.Scope = *d.Scope
	}
	if d.Repo != nil {
		n.Repo = *d.Repo
	}
	switch trimmed := bytes.TrimSpace(d.Replaces); {
	case len(trimmed) == 0:
	case string(trimmed) == "null":
		n.Replaces = nil
	default:
		var line string
		if json.Unmarshal(trimmed, &line) != nil {
			return n, invalid("note %s: replaces is a note line or null", n.ID)
		}
		n.Replaces = &line
	}
	switch {
	case n.Scope != "fleet" && n.Scope != "repo":
		return n, invalid("note %s: scope is fleet or repo", n.ID)
	case n.Scope == "repo" && !repoOK(n.Repo):
		return n, invalid("note %s: repo is <owner>/<repo>", n.ID)
	case n.Note == "" || utf8.RuneCountInString(n.Note) > maxNoteChars || !crew.ValidNote(noteLine(o, n)):
		return n, invalid("note %s: the note is one line of visible text, at most %d characters", n.ID, maxNoteChars)
	case n.Replaces != nil && !crew.ValidNote("- "+*n.Replaces):
		return n, invalid("note %s: replaces is not a note line", n.ID)
	}
	if n.Scope == "fleet" {
		n.Repo = ""
	}
	return n, nil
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

// savedWrites checks the changes to saved lines against the kept notes' writes and gives the write for each, in order.
func (s *Service) savedWrites(saved []SavedNoteChange, kept []crewapi.NoteWrite) ([]crewapi.NoteWrite, error) {
	date := s.now().UTC().Format(time.DateOnly)
	var writes []crewapi.NoteWrite
	named := map[crewapi.NoteWrite]bool{}
	for i, c := range saved {
		w := crewapi.NoteWrite{Member: c.Member, Repo: c.Repo, Remove: c.Line}
		switch {
		case !crew.ValidName(c.Member):
			return nil, invalid("saved change %d: member is a member name", i)
		case c.Scope != "fleet" && c.Scope != "repo":
			return nil, invalid("saved change %d: scope is fleet or repo", i)
		case c.Scope == "repo" && !repoOK(c.Repo):
			return nil, invalid("saved change %d: repo is <owner>/<repo>", i)
		case c.Scope == "fleet" && c.Repo != "":
			return nil, invalid("saved change %d: the fleet scope takes no repo", i)
		case !crew.ValidNote("- " + c.Line):
			return nil, invalid("saved change %d: line is not a note line", i)
		case named[w]:
			return nil, invalid("saved change %d: another change names the same line", i)
		case slices.ContainsFunc(kept, func(k crewapi.NoteWrite) bool {
			return k.Member == c.Member && k.Repo == c.Repo && k.Replaces == c.Line
		}):
			return nil, invalid("saved change %d: a kept note replaces the same line", i)
		}
		named[w] = true
		switch c.Decision {
		case "remove":
			if c.Note != nil {
				return nil, invalid("saved change %d: a removal takes no note", i)
			}
		case "replace":
			var note string
			if c.Note != nil {
				note = strings.TrimSpace(*c.Note)
			}
			line := "- " + date + " (engineer): " + note
			if note == "" || utf8.RuneCountInString(note) > maxNoteChars || !crew.ValidNote(line) {
				return nil, invalid("saved change %d: the note is one line of visible text, at most %d characters", i, maxNoteChars)
			}
			w = crewapi.NoteWrite{Member: c.Member, Repo: c.Repo, Line: line, Replaces: c.Line}
		default:
			return nil, invalid("saved change %d: %q is not remove or replace", i, c.Decision)
		}
		writes = append(writes, w)
	}
	return writes, nil
}

// notesRefusal says which part of a notes answer a refused write belongs to; the first saved writes are the saved changes.
func notesRefusal(err error, saved int, ids []string) error {
	var refused *crewapi.NoteRefusedError
	if !errors.As(err, &refused) {
		return err
	}
	if i := refused.Index; i < saved {
		return &crewRefusedError{Msg: fmt.Sprintf("saved change %d: its line is no longer in its scope; nothing was changed.", i), Saved: &i}
	}
	id := ids[refused.Index-saved]
	out := &crewRefusedError{Msg: "note " + id + ": " + refused.Error() + "; nothing was changed. Make room, drop it or edit its scope.", Note: id}
	for _, o := range refused.Over {
		scope := NoteScope{o.Member, "fleet", ""}
		if o.Repo != "" {
			scope = NoteScope{o.Member, "repo", o.Repo}
		}
		out.OverCap = append(out.OverCap, overScope{scope, o.Over})
	}
	return out
}

// carryOver moves an answered item's processing proposals to the fleet's open item. The answer is already written, so a
// failure is only logged.
func (s *Service) carryOver(fleet FleetInfo, from Item, notes []CrewNote, tidies []NoteScope) {
	defer s.KickCrewCheck()
	defer s.drainOverflow(fleet.Key, true)
	o, _ := from.CrewObject()
	if _, err := mergeCrewNotes(s.Home, fleet, s.now, crewMerge{notes: sourced(from.ID, o, notes), tidies: tidies}); err != nil {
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

// AnswerCrewNotes writes the kept and edited notes to the fleet's crew, all or none, then publishes the answer. The
// fleet's note files change only here, saved changes first. Only checked proposals are decided; processing ones move to
// the next item.
func (s *Service) AnswerCrewNotes(id string, req CrewNotesRequest) error {
	var fleet FleetInfo
	var from Item
	var carried []CrewNote
	err := s.writeAnswered(AdmiralSession, id, KindCrewNotes, func(it Item) (any, []outcomes.Record, error) {
		from = it
		o, _ := it.CrewObject()
		processing := map[string]bool{}
		for _, n := range o.Notes {
			processing[n.ID] = isProcessing(n)
		}
		for nid := range req.Notes {
			if busy, ok := processing[nid]; !ok {
				return nil, nil, invalid("the item has no note %q", nid)
			} else if busy {
				return nil, nil, invalid("note %s is still processing, so it takes no decision", nid)
			}
		}
		answers := dismissedAnswers(o)
		var writes []crewapi.NoteWrite
		var ids []string
		var kept []CrewNote
		var recs []outcomes.Record
		for _, n := range o.Notes {
			if isProcessing(n) {
				carried = append(carried, n)
				continue
			}
			d, ok := req.Notes[n.ID]
			if !ok {
				return nil, nil, invalid("note %s has no decision", n.ID)
			}
			switch d.Decision {
			case "keep", "drop":
				if d.Note != nil || d.Scope != nil || d.Repo != nil || len(d.Replaces) > 0 {
					return nil, nil, invalid("note %s is %s, so it takes no changes", n.ID, d.Decision)
				}
				answers[n.ID] = crewNoteAnswer{Decision: d.Decision}
			case "edit":
				e, err := edited(o, n, d)
				if err != nil {
					return nil, nil, err
				}
				n = e
				answers[n.ID] = crewNoteAnswer{"edit", n.Note, n.Scope, n.Repo}
			default:
				return nil, nil, invalid("note %s: %q is not keep, edit or drop", n.ID, d.Decision)
			}
			if d.Decision != "drop" {
				kept = append(kept, n)
			}
			recs = append(recs, notesRecord(it, o, n, d.Decision))
		}
		// A replacement needs no room and may free a line, so every one goes before the appends.
		for _, replacing := range []bool{true, false} {
			for _, n := range kept {
				if (n.Replaces != nil) == replacing {
					writes, ids = append(writes, writeOf(o, n)), append(ids, n.ID)
				}
			}
		}
		saved, err := s.savedWrites(req.Saved, writes)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range req.Saved {
			recs = append(recs, outcomes.Record{Ship: o.Ship, Event: "crew_note_" + crewVerb[c.Decision], Fields: map[string]any{"item": it.ID, "kind": KindCrewNotes, "member": c.Member, "scope": c.Scope}})
		}
		f, err := s.crewFleet(o)
		if err != nil {
			return nil, nil, err
		}
		fleet = f
		if writes = append(saved, writes...); len(writes) > 0 {
			if err := crewapi.ApplyNotes(s.Home, fleet.Key, writes); err != nil {
				return nil, nil, notesRefusal(err, len(saved), ids)
			}
		}
		file := struct {
			Version  int                       `json:"version"`
			ID       string                    `json:"id"`
			Kind     string                    `json:"kind"`
			Answered string                    `json:"answered"`
			Notes    map[string]crewNoteAnswer `json:"notes"`
			Saved    []SavedNoteChange         `json:"saved,omitempty"`
		}{1, id, KindCrewNotes, time.Now().UTC().Format(time.RFC3339), answers, req.Saved}
		return file, recs, nil
	})
	if err == nil {
		var tidies []NoteScope
		o, _ := from.CrewObject()
		for _, sc := range o.Scopes {
			if sc.Tidy {
				tidies = append(tidies, sc.noteScope())
			}
		}
		s.carryOver(fleet, from, carried, tidies)
		s.Refresh()
	}
	return err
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

// dropCrewNotes is Remove on a crew_notes item: every checked note dropped, which writes nothing and needs no configured
// fleet. Processing ones move to the next item.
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
		for _, n := range o.Notes {
			if isProcessing(n) {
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
		s.carryOver(fleet, from, carried, nil)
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

// DismissCrewNote drops one proposal of a crew_notes item now, writing nothing to the fleet's crew. The note leaves the
// item for good; dismissing its last note answers the item the way Remove would. answered says which happened.
func (s *Service) DismissCrewNote(id, noteID string) (answered bool, err error) {
	answered, fleet, err := s.dismissCrewNote(id, noteID)
	if err == nil {
		s.drainOverflow(fleet, true)
		s.KickCrewCheck()
		s.Refresh()
	}
	return answered, err
}

func (s *Service) dismissCrewNote(id, noteID string) (answered bool, fleet string, err error) {
	if !idPattern.MatchString(id) {
		return false, fleet, ErrNotFound
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if err := s.settleItem(id); err != nil {
		return false, fleet, err
	}
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return false, fleet, ErrNotFound
	}
	it, err := ReadItem(dir, AdmiralSession, id)
	done := Answered(dir, id)
	dir.Close()
	switch {
	case err != nil:
		return false, fleet, ErrNotFound
	case it.Kind != KindCrewNotes:
		return false, fleet, invalid("item %s is a %s, not crew notes", id, it.Kind)
	case done:
		return false, fleet, ErrAnswered
	}
	o, _ := it.CrewObject()
	fleet = o.Fleet
	at := slices.IndexFunc(o.Notes, func(n CrewNote) bool { return n.ID == noteID })
	if at < 0 {
		return false, fleet, invalid("the item has no note %q", noteID)
	}
	n := o.Notes[at]
	rec := notesRecord(it, o, n, "drop")
	n.Check, n.CheckRef, n.CheckItem, n.Status = "", "", "", ""
	o.Notes = slices.Delete(slices.Clone(o.Notes), at, at+1)
	o.Dismissed = append(o.Dismissed, n)
	o.Scopes = slices.DeleteFunc(slices.Clone(o.Scopes), func(sc CrewScope) bool {
		return !sc.Tidy && !slices.ContainsFunc(o.Notes, func(n CrewNote) bool { return scopeOf(n) == sc.noteScope() })
	})
	if len(o.Notes) == 0 && len(o.Scopes) == 0 {
		err = s.closeCrewItem(o, id, []outcomes.Record{rec})
		return err == nil, fleet, err
	}
	// The labels left stand: dropping a note frees no saved line, so only the room it needed goes.
	o.OverCap = overCapScopes(s.Home, o.Fleet, o.Notes)
	b, _, err := fitCrewItem(&o, func(o CrewObject) ([]byte, error) { return withCrewObject(it, o) })
	if err != nil {
		return false, fleet, err
	}
	if err := writeCrewItem(s.Home, id, b); err != nil {
		return false, fleet, err
	}
	if s.Outcomes != nil {
		s.Outcomes.Enqueue(rec, nil)
	}
	return false, fleet, nil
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

func (s *Service) serveDismissCrewNote(w http.ResponseWriter, r *http.Request) {
	id, note := r.PathValue("id"), r.PathValue("note")
	answered, err := s.DismissCrewNote(id, note)
	if err != nil || answered {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": note})
}

func (s *Service) serveCrewNotes(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req CrewNotesRequest
	if !decode(w, r, 1<<20, &req) {
		return
	}
	respond(w, AdmiralSession, id, ReviewResult{}, s.AnswerCrewNotes(id, req))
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
