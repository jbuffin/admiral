package inbox

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/crewplan"
)

// PlanChoice is what the engineer makes of one change of a plan: left out, or written with their own note.
type PlanChoice struct {
	LeaveOut bool    `json:"leave_out,omitempty"`
	Note     *string `json:"note,omitempty"`
}

// AcceptRequest names each scope to apply by id, with the revision of the plan that was read.
type AcceptRequest struct {
	Plans   map[string]string     `json:"plans"`
	Changes map[string]PlanChoice `json:"changes,omitempty"`
}

// crewStaleError is scopes whose notes are not the ones their plan was made from; nothing was written.
type crewStaleError struct{ Scopes []string }

func (e *crewStaleError) Error() string {
	return "the notes changed since this plan was made, so it is being made again; nothing was changed"
}

// A test stops the process at these points: before the swap of the notes files, after it, and once an accept
// has answered the item.
var (
	beforeCrewSwap  = func(itemID string) {}
	afterCrewSwap   = func(itemID string) {}
	afterCrewAnswer = func(itemID string) {}
)

func crewAnswerFile(id string, answers map[string]crewNoteAnswer) any {
	return struct {
		Version  int                       `json:"version"`
		ID       string                    `json:"id"`
		Kind     string                    `json:"kind"`
		Answered string                    `json:"answered"`
		Notes    map[string]crewNoteAnswer `json:"notes"`
	}{1, id, KindCrewNotes, time.Now().UTC().Format(time.RFC3339), answers}
}

// AcceptCrewPlans writes each named scope as its plan and the engineer's choices say, all scopes or none,
// answers the item and moves the scopes not named to the open one.
func (s *Service) AcceptCrewPlans(id string, req AcceptRequest) error {
	fleet, err := s.acceptPlans(id, req)
	if fleet != "" {
		s.drainOverflow(fleet, true)
	}
	s.KickCrewCheck()
	s.Refresh()
	return err
}

// acceptPlans gives the fleet once the item is answered.
func (s *Service) acceptPlans(id string, req AcceptRequest) (string, error) {
	if !idPattern.MatchString(id) {
		return "", ErrNotFound
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if err := s.settleItem(id); err != nil {
		return "", err
	}
	it, o, err := s.unansweredCrewItem(id)
	if err != nil {
		return "", err
	}
	if _, err := s.crewFleet(o); err != nil {
		return "", err
	}
	c, err := s.planChange(it, o, req)
	var stale *crewStaleError
	if errors.As(err, &stale) {
		return "", errors.Join(err, s.replanStale(it, o, stale.Scopes))
	}
	if err != nil {
		return "", err
	}
	if err := writeChange(s.Home, c); err != nil {
		return "", err
	}
	forget := func() error { return os.Remove(changePath(s.Home, c.Fleet, c.Item)) }
	beforeCrewSwap(id)
	if err := crewapi.SwapNotes(s.Home, c.Fleet, c.swaps(false)); err != nil {
		var changed *crewapi.NotesChangedError
		if !errors.As(err, &changed) {
			return "", errors.Join(err, forget())
		}
		stale = &crewStaleError{}
		for _, i := range changed.Scopes {
			stale.Scopes = append(stale.Scopes, scopeID(scopeOfSwap(c.Scopes[i].NoteSwap)))
		}
		return "", errors.Join(stale, forget(), s.replanStale(it, o, stale.Scopes))
	}
	afterCrewSwap(id)
	if err := s.answerChange(c); err != nil {
		// The record stays when the files can't be put back, for the next settle to answer the item.
		if back := crewapi.SwapNotes(s.Home, c.Fleet, c.swaps(true)); back != nil {
			return "", errors.Join(err, back)
		}
		return "", errors.Join(err, forget())
	}
	afterCrewAnswer(id)
	// The item is answered and the notes are written: what fails from here is finished by the next settle.
	if _, err := s.finishAccept(c); err != nil {
		s.settleLater(true)
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: accepted, not finished: %v\n", id, err)
	}
	return c.Fleet, nil
}

// settleItem brings an earlier accept or undo of the item that is halfway to a rest.
func (s *Service) settleItem(id string) error {
	c, found, err := itemChange(s.Home, id)
	if err != nil || !found {
		return err
	}
	_, err = s.settle(c)
	return err
}

func (s *Service) unansweredCrewItem(id string) (Item, CrewObject, error) {
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return Item{}, CrewObject{}, ErrNotFound
	}
	defer dir.Close()
	it, err := ReadItem(dir, AdmiralSession, id)
	switch {
	case err != nil:
		return it, CrewObject{}, ErrNotFound
	case it.Kind != KindCrewNotes:
		return it, CrewObject{}, invalid("item %s is a %s, not crew notes", id, it.Kind)
	case Answered(dir, id):
		return it, CrewObject{}, ErrAnswered
	}
	o, _ := it.CrewObject()
	return it, o, nil
}

// replanStale has the stale scopes planned again at once.
func (s *Service) replanStale(it Item, o CrewObject, stale []string) error {
	for i := range o.Scopes {
		if sc := &o.Scopes[i]; slices.Contains(stale, sc.ID) {
			o.replan(sc)
		}
	}
	b, more, err := fitCrewItem(&o, func(o CrewObject) ([]byte, error) { return withCrewObject(it, o) })
	if err != nil {
		return err
	}
	return writeQueuedCrewNotes(s.Home, o.Fleet, it.ID, b, append(more, stale...), s.now(), true)
}

func scopeOfSwap(w crewapi.NoteSwap) NoteScope {
	if w.Repo == "" {
		return NoteScope{Member: w.Member, Scope: "fleet"}
	}
	return NoteScope{Member: w.Member, Scope: "repo", Repo: w.Repo}
}

// planChange checks the request against the item and the notes files, each read once, and gives the record of
// what accepting it will do. Staleness is told before anything about the choices: a new plan has new ids.
func (s *Service) planChange(it Item, o CrewObject, req AcceptRequest) (crewChange, error) {
	c := crewChange{Item: it.ID, Fleet: o.Fleet, State: changeAccepting, Ship: o.Ship, Answer: dismissedAnswers(o)}
	if len(req.Plans) == 0 {
		return c, invalid("name the plans to accept, each scope id with its revision")
	}
	for id := range req.Plans {
		if !slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == id }) {
			return c, invalid("the item has no scope %q", id)
		}
	}
	var named []CrewScope
	var texts []*string
	var stale []string
	for _, sc := range o.Scopes {
		rev, ok := req.Plans[sc.ID]
		if !ok {
			c.Carry = append(c.Carry, sc)
			continue
		}
		text, err := crewapi.ReadNotes(s.Home, o.Fleet, sc.Member, sc.Repo)
		if err != nil {
			return c, err
		}
		saved := crew.ParseNotes(noteLines(text))
		if sc.State != scopeReady || sc.Plan != rev || sc.Base != crewplan.Fingerprint(planInputFrom(s.Home, o, sc, saved)) {
			stale = append(stale, sc.ID)
			continue
		}
		named, texts = append(named, sc), append(texts, text)
	}
	if len(stale) > 0 {
		return c, &crewStaleError{Scopes: stale}
	}
	for id := range req.Changes {
		if !slices.ContainsFunc(named, func(sc CrewScope) bool {
			return slices.ContainsFunc(sc.Changes, func(ch crewplan.Change) bool { return ch.ID == id })
		}) {
			return c, invalid("the accepted plans have no change %q", id)
		}
	}
	for i, sc := range named {
		changed, err := applyPlan(o, sc, texts[i], req.Changes, c.Answer)
		if err != nil {
			return c, err
		}
		c.Scopes = append(c.Scopes, changed)
	}
	for _, n := range sourced(it.ID, o, slices.Clone(o.Notes)) {
		if !slices.ContainsFunc(named, func(sc CrewScope) bool { return sc.noteScope() == scopeOf(n) }) {
			c.CarryNotes = append(c.CarryNotes, n)
			continue
		}
		if _, ok := c.Answer[n.ID]; !ok {
			c.Answer[n.ID] = crewNoteAnswer{Decision: "drop"}
		}
		c.Notes = append(c.Notes, n)
	}
	return c, nil
}

// noteLines splits a notes file's text; no file has no lines.
func noteLines(text *string) []string {
	if text == nil {
		return nil
	}
	return strings.Split(*text, "\n")
}

func countNotes(lines []string) (n int) {
	for _, l := range lines {
		if crew.ValidNote(strings.TrimSuffix(l, "\r")) {
			n++
		}
	}
	return n
}

// applyPlan builds the scope's new text from text, touching only the note lines its changes name, and says in
// answers what became of each proposal.
func applyPlan(o CrewObject, sc CrewScope, text *string, choices map[string]PlanChoice, answers map[string]crewNoteAnswer) (changedScope, error) {
	out := changedScope{NoteSwap: crewapi.NoteSwap{Member: sc.Member, Repo: sc.Repo, From: text, To: text}, Tidy: sc.Tidy, Lines: []writtenLine{}}
	lines := noteLines(text)
	crlf := len(lines) > 1 && strings.HasSuffix(lines[0], "\r")
	taken := make([]bool, len(lines))
	put := map[int]string{} // the line that takes the place of a removed one
	var added []string
	changed := false
	for _, ch := range sc.Changes {
		choice, chosen := choices[ch.ID]
		decide := func(decision, note string) {
			for _, id := range ch.Proposals {
				answers[id] = crewNoteAnswer{Decision: decision, Note: note}
			}
		}
		writes := ch.Action != "drop" && ch.Action != "skip"
		switch {
		case choice.LeaveOut && choice.Note != nil:
			return out, invalid("change %s: it is left out or edited, not both", ch.ID)
		case chosen && choice.Note != nil && !writes:
			return out, invalid("change %s: it writes no note to edit", ch.ID)
		case choice.LeaveOut || ch.Action == "skip":
			decide("drop", "")
			continue
		}
		var at []int
		for _, saved := range ch.Saved {
			i := 0
			for ; i < len(lines) && (taken[i] || strings.TrimSuffix(lines[i], "\r") != saved); i++ {
			}
			if i == len(lines) {
				return out, fmt.Errorf("inbox: change %s: a saved line is not in the file", ch.ID)
			}
			taken[i] = true
			at = append(at, i)
			changed = true
		}
		if !writes {
			continue
		}
		note, decision := ch.Note, "keep"
		if ch.Action == "replace" {
			decision = "replace"
		}
		if choice.Note != nil {
			if note = strings.TrimSpace(*choice.Note); note != ch.Note {
				decision = "edit"
			}
		}
		date, ship := origin(o, ch)
		line := "- " + date + " (" + ship + "): " + note
		if note == "" || len(note) > crewapi.MaxNoteText || strings.ContainsAny(note, "\r\n") || !crew.ValidNote(line) {
			return out, invalid("change %s: the note is one line of visible text, at most %d bytes", ch.ID, crewapi.MaxNoteText)
		}
		ships := slices.Clone(ch.Ships)
		if !slices.Contains(ships, ship) {
			ships = append(ships, ship)
		}
		out.Lines = append(out.Lines, writtenLine{Line: line, Ships: ships, Before: ch.Saved})
		written := ""
		if decision == "edit" {
			written = note
		}
		decide(decision, written)
		changed = true
		if len(at) > 0 {
			put[slices.Min(at)] = line
		} else {
			added = append(added, line)
		}
	}
	if !changed {
		return out, nil
	}
	ending := ""
	if crlf {
		ending = "\r"
	}
	var result []string
	for i, l := range lines {
		if line, ok := put[i]; ok {
			result = append(result, line+strings.TrimPrefix(l, strings.TrimSuffix(l, "\r")))
		} else if !taken[i] {
			result = append(result, l)
		}
	}
	// A file with no final newline whose last line goes keeps the ending of the line now last.
	if n := len(lines) - 1; n > 0 && taken[n] && lines[n] != "" && len(result) > 0 {
		if _, replaced := put[n]; !replaced {
			result = append(result, "")
		}
	}
	if len(added) > 0 {
		if n := len(result); n > 0 && result[n-1] == "" {
			result = result[:n-1]
		} else if n > 0 {
			result[n-1] += ending
		}
		for _, line := range added {
			result = append(result, line+ending)
		}
		result = append(result, "")
	}
	// A file already past the cap by hand may still be accepted, so long as it grows no longer.
	if after := countNotes(result); after > crew.NoteCap && after > countNotes(lines) {
		return out, invalid("scope %s: these choices would leave %d notes, over %d", sc.ID, after, crew.NoteCap)
	}
	joined := strings.Join(result, "\n")
	out.To = &joined
	if strings.Trim(joined, " \t\r\n") == "" {
		out.To = nil
	}
	return out, nil
}

// origin is the date and ship a written line carries: those of the first ship to propose among the change's
// proposals, or with none, of the newest saved line it takes the place of.
func origin(o CrewObject, ch crewplan.Change) (date, ship string) {
	for _, n := range o.Notes {
		if !slices.Contains(ch.Proposals, n.ID) {
			continue
		}
		if from := originOf(o, n); date == "" || from.RunDate < date {
			date, ship = from.RunDate, from.Ship
		}
	}
	if date != "" {
		return date, ship
	}
	for _, line := range ch.Saved {
		head, _, _ := strings.Cut(strings.TrimPrefix(line, "- "), "): ")
		if d, s, ok := strings.Cut(head, " ("); ok && d >= date {
			date, ship = d, s
		}
	}
	return date, ship
}

// UndoCrewPlans puts back every file an accept wrote, all or none, and its proposals on the open item. It
// works once.
func (s *Service) UndoCrewPlans(id string) error {
	err := s.undoPlans(id)
	s.KickCrewCheck()
	s.Refresh()
	return err
}

func (s *Service) undoPlans(id string) error {
	if !idPattern.MatchString(id) {
		return ErrNotFound
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if err := s.settleItem(id); err != nil {
		return err
	}
	c, found, err := itemChange(s.Home, id)
	switch {
	case err != nil:
		return err
	case !found:
		return &crewRefusedError{Msg: "there is nothing to undo for item " + id}
	case c.State != changeAccepted:
		return &crewRefusedError{Msg: "item " + id + " was already undone"}
	}
	if _, err := s.crewFleet(CrewObject{Fleet: c.Fleet}); err != nil {
		return err
	}
	c.State = changeUndoing
	if err := writeChange(s.Home, c); err != nil {
		return err
	}
	beforeCrewSwap(id)
	if err := crewapi.SwapNotes(s.Home, c.Fleet, c.swaps(true)); err != nil {
		c.State = changeAccepted
		var changed *crewapi.NotesChangedError
		if !errors.As(err, &changed) {
			return errors.Join(err, writeChange(s.Home, c))
		}
		var names []string
		for _, i := range changed.Scopes {
			sc, where := c.Scopes[i], "the fleet"
			if sc.Repo != "" {
				where = sc.Repo
			}
			names = append(names, sc.Member+"'s notes for "+where)
		}
		return errors.Join(&crewRefusedError{Msg: strings.Join(names, " and ") + " changed since they were accepted; nothing was undone"}, writeChange(s.Home, c))
	}
	afterCrewSwap(id)
	if _, err := s.finishUndo(c); err != nil {
		s.settleLater(true)
		return fmt.Errorf("inbox: the notes are put back, and the proposals are not yet: %w", err)
	}
	return nil
}

func (s *Service) serveAcceptPlans(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req AcceptRequest
	if !decode(w, r, 1<<20, &req) {
		return
	}
	respond(w, AdmiralSession, id, ReviewResult{}, s.AcceptCrewPlans(id, req))
}

func (s *Service) serveUndoPlans(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct{}
	if !decode(w, r, 1<<10, &req) {
		return
	}
	if err := s.UndoCrewPlans(id); err != nil {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"undone": id})
}
