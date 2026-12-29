package inbox

// The open crew notes item carries a merge plan for each scope, and the job here keeps the plans current.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewplan"
	"github.com/jbuffin/admiral/internal/judge"
)

// CrewJudgeTimeout leaves room for the model's thinking, which makes a normal call take minutes; one slow call still
// holds every fleet's later plans.
const CrewJudgeTimeout = 5 * time.Minute

const crewJudgeBudgetUSD = 0.25

const (
	scopeWorking = "working"
	scopeReady   = "ready"
	scopeFailed  = "failed"
)

const causeTooBig = "too_big"

// retryAfter is the wait after each failure in a row; after one more, Admiral stops trying by itself.
var retryAfter = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// CrewScope is one scope of a crew notes item with what accepting it would do. A working scope's plan is out of date.
type CrewScope struct {
	ID     string `json:"id"`
	Member string `json:"member"`
	Role   string `json:"role"`
	Scope  string `json:"scope"`
	Repo   string `json:"repo,omitempty"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	// Cause is why Error: the plan's cause, or too_big.
	Cause string `json:"cause,omitempty"`
	// Tries counts the failed plans in a row from the same notes, and RetryAt is when Admiral makes the next by itself.
	Tries   int        `json:"tries,omitempty"`
	RetryAt *time.Time `json:"retry_at,omitempty"`
	Basis   string     `json:"basis,omitempty"`
	Plan    string     `json:"plan,omitempty"`
	// Base is the fingerprint of what the plan was made from.
	Base   string `json:"base,omitempty"`
	Before int    `json:"before"`
	After  int    `json:"after"`
	Limit  int    `json:"limit"`
	Tidy   bool   `json:"tidy,omitempty"`
	// Tidied marks a plan that came from a tidy, so planning it over, accepting it or moving it still knows.
	Tidied  bool              `json:"tidied,omitempty"`
	Changes []crewplan.Change `json:"changes"`
}

func (sc CrewScope) noteScope() NoteScope { return NoteScope{sc.Member, sc.Scope, sc.Repo} }

func (sc *CrewScope) forgetTries() { sc.Cause, sc.Tries, sc.RetryAt = "", 0, nil }

func scopeID(s NoteScope) string { return itemHash(s.Member, s.Scope, s.Repo) }

// scope is the object's scope s, added when it has none.
func (o *CrewObject) scope(s NoteScope, role string) *CrewScope {
	id := scopeID(s)
	at := slices.IndexFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == id })
	if at < 0 {
		o.Scopes = append(o.Scopes, CrewScope{ID: id, Member: s.Member, Role: role, Scope: s.Scope, Repo: s.Repo,
			State: scopeWorking, Limit: crew.NoteCap, Changes: []crewplan.Change{}})
		at = len(o.Scopes) - 1
	}
	return &o.Scopes[at]
}

// unplanned is whether the note's scope is still waiting for its plan.
func (o *CrewObject) unplanned(n CrewNote) bool {
	return slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.noteScope() == scopeOf(n) && sc.State == scopeWorking })
}

// working marks the note's scope as out of date and gives its id.
func (o *CrewObject) working(n CrewNote) string {
	sc := o.scope(scopeOf(n), n.Role)
	sc.State, sc.Tidied = scopeWorking, false // a new note is planned as one, not tidied again
	sc.forgetTries()
	return sc.ID
}

// planInput is what a plan of the scope is made from. The plan, the check before it is saved and the check on reading
// it must all use this, or a scope never stops being out of date.
func planInput(records *changeRecords, o CrewObject, sc CrewScope) crewplan.Input {
	return planInputFrom(records, o, sc, savedNotes(records.home, o.Fleet, sc.noteScope()))
}

// planInputFrom takes the saved notes from a caller that read the file itself.
func planInputFrom(records *changeRecords, o CrewObject, sc CrewScope, saved []string) crewplan.Input {
	in := crewplan.Input{Member: sc.Member, Where: "fleet", Tidy: sc.Tidy || sc.Tidied}
	if sc.Scope == "repo" {
		in.Where = "repo " + sc.Repo
	}
	var ships map[string][]string
	if len(saved) > 0 {
		ships = records.acceptedShips(o.Fleet, sc.noteScope())
	}
	for _, line := range saved {
		in.Saved = append(in.Saved, crewplan.Saved{Line: "- " + line, Ships: ships["- "+line]})
	}
	for _, n := range o.Notes {
		if scopeOf(n) != sc.noteScope() {
			continue
		}
		p := crewplan.Proposal{ID: n.ID, Note: n.Note}
		if n.Replaces != nil {
			p.Replaces = *n.Replaces
		}
		for _, source := range n.Sources {
			p.Ships = append(p.Ships, source.Ship)
		}
		if len(p.Ships) == 0 {
			p.Ships = []string{o.Ship}
		}
		in.Proposals = append(in.Proposals, p)
	}
	return in
}

// outdated says that the scope's notes are not the ones its plan was made from.
func outdated(records *changeRecords, o CrewObject, sc CrewScope) bool {
	return sc.State == scopeWorking || sc.Base != crewplan.Fingerprint(planInput(records, o, sc))
}

// openCrewItems is every unanswered crew notes item, oldest first.
func openCrewItems(home string) []Item {
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return nil
	}
	defer dir.Close()
	var out []Item
	for _, it := range scanShip(dir, AdmiralSession) {
		if _, ok := it.CrewObject(); ok && it.Kind == KindCrewNotes && !Answered(dir, it.ID) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b Item) int { return a.Created.Compare(b.Created) })
	return out
}

// noteDirs is every directory that holds, or is to hold, the notes of an open item's scopes. Directories, since an
// editor saves by renaming a new file over the old one. Their parents too, so one made later is noticed.
func noteDirs(home string) []string {
	var out []string
	for _, it := range openCrewItems(home) {
		o, _ := it.CrewObject()
		for _, sc := range o.Scopes {
			fleet := filepath.Join(home, "fleets", o.Fleet)
			dir := filepath.Join(fleet, "crew", "memory")
			parts := []string{sc.Member}
			if owner, _, ok := crew.SplitRepo(sc.Repo); ok {
				parts = append(parts, "repos", owner)
			}
			out = append(out, filepath.Dir(fleet), fleet, filepath.Join(fleet, "crew"), dir)
			for _, part := range parts {
				dir = filepath.Join(dir, part)
				out = append(out, dir)
			}
		}
	}
	return out
}

// stuck says why the scope cannot be planned as it is now, "" when it can.
func stuck(e queueEntry, records *changeRecords, o CrewObject, sc CrewScope) string {
	q := e.Scopes[sc.ID]
	if q.Failed == "" || q.Base != crewplan.Fingerprint(planInput(records, o, sc)) {
		return ""
	}
	return q.Failed
}

// servedScopes shows a scope whose notes changed since its plan as working, and queues it: a notes file is edited by
// hand or on the Crew page, which tells nobody. It takes no lock an answer holds, so a list can be read under one.
func (s *Service) servedScopes(it Item, records *changeRecords) Item {
	o, ok := it.CrewObject()
	if !ok || it.Kind != KindCrewNotes || len(o.Scopes) == 0 {
		return it
	}
	if _, err := os.Lstat(filepath.Join(s.Home, "inbox", AdmiralSession, answerName(it.ID))); err == nil {
		return it
	}
	var stale []string
	entry := readQueueEntry(s.Home, o.Fleet, it.ID)
	failed := false
	o.Scopes = slices.Clone(o.Scopes)
	for i := range o.Scopes {
		sc := &o.Scopes[i]
		if why := stuck(entry, records, o, *sc); why != "" {
			sc.State, sc.Error, sc.Changes = scopeFailed, why, []crewplan.Change{}
			sc.Plan, sc.Basis, failed = "", "", true
			sc.forgetTries()
			sc.Cause = causeTooBig
		} else if sc.State != scopeWorking && outdated(records, o, *sc) {
			sc.State = scopeWorking
			sc.forgetTries()
			stale = append(stale, sc.ID)
		}
	}
	if len(stale) == 0 && !failed {
		return it
	}
	if len(stale) > 0 {
		s.noticed(o.Fleet, it.ID, stale)
	}
	object, err := json.Marshal(o)
	if err != nil {
		return it
	}
	it.fields = maps.Clone(it.fields)
	it.fields[KindCrewNotes] = object
	return it
}

// noticed starts the wait of the scopes that are not already waiting, so reading an edit again never puts it off.
func (s *Service) noticed(fleetKey, itemID string, scopes []string) {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, fleetKey, itemID)
	scopes = slices.DeleteFunc(scopes, func(id string) bool { _, ok := entry.Scopes[id]; return ok })
	if len(scopes) == 0 {
		return
	}
	entry.arrive(scopes, s.now())
	if err := writeQueueEntry(s.Home, fleetKey, itemID, entry); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: not queued: %v\n", itemID, err)
		return
	}
	s.KickCrewCheck()
}

func (s *Service) crewLoop(ctx context.Context) {
	kick := s.crewKick()
	after := s.After
	if after == nil {
		after = time.After
	}
	s.startDrain()
	s.KickCrewCheck() // scopes left working by the last Admiral
	var due <-chan time.Time
	for {
		select {
		case <-kick:
		case <-due:
		case <-ctx.Done():
			return
		}
		due = nil
		wait, again := s.checkCrewQueue(ctx)
		if again {
			s.KickCrewCheck()
		}
		if wait > 0 {
			due = after(wait)
		}
	}
}

// CheckCrewQueue plans every scope that is due, planSlots of them at a time.
func (s *Service) CheckCrewQueue(ctx context.Context) { s.checkCrewQueue(ctx) }

type dueScope struct{ item, scope string }

// planSlots is how many scopes are planned side by side.
const planSlots = 3

// planned is what planScope gave for one scope.
type planned struct {
	d           dueScope
	wrote, lost bool
	err         error
	try         triedPlan
}

// triedPlan is an automatic try whose result could not be saved, kept so it still counts.
type triedPlan struct {
	base    string
	tries   int
	retryAt *time.Time
}

// planAgain is the wait after a write that failed, so a full disk is not a tight loop.
const planAgain = time.Minute

func waits(e queueEntry, sc CrewScope) bool {
	_, queued := e.Scopes[sc.ID]
	return queued || sc.State == scopeWorking
}

// dueAt is when the scope may be planned, never sooner than planAgain after a write that failed; ok is false when it
// waits for nothing, and auto says the time is that of a try Admiral makes by itself.
func (s *Service) dueAt(e queueEntry, records *changeRecords, o CrewObject, sc CrewScope, d dueScope) (at time.Time, auto, ok bool) {
	switch {
	case stuck(e, records, o, sc) != "":
		return at, false, false
	case waits(e, sc):
		at = e.due(d.scope)
	case outdated(records, o, sc):
		return at, false, false // it waits like a new note, from when it is queued
	default:
		retryAt, tries := sc.RetryAt, sc.Tries
		if t, unsaved := s.unsavedTries[d]; unsaved && t.base == sc.Base {
			retryAt, tries = t.retryAt, t.tries
		}
		switch {
		case retryAt != nil:
			at = *retryAt
		// A failure from before tries were counted is due at once.
		case sc.Error == "" || sc.Cause != "" || tries != 0 || sc.Error == planTooBig || sc.Error == proposalTooBig:
			return at, false, false
		}
		auto = true
	}
	if not := s.crewNotBefore[d]; not.After(at) {
		at = not
	}
	return at, auto, true
}

// checkCrewQueue also gives how long until the next scope is due, zero when none waits, and again when one fell due
// while this pass ran or lost its plan to a change, which no timer or kick would otherwise wake.
func (s *Service) checkCrewQueue(ctx context.Context) (wait time.Duration, again bool) {
	s.crewMu.Lock()
	defer s.crewMu.Unlock()
	s.retrySettle()
	s.retryDrains()
	dropLeftoverEntries(s.Home)
	now := s.now()
	var due, tries []dueScope // automatic tries go after every other due scope
	listed := map[dueScope]bool{}
	records := &changeRecords{home: s.Home}
	for _, it := range openCrewItems(s.Home) {
		o, _ := it.CrewObject()
		entry := s.queueOutdated(it.ID, o, records, now)
		for _, sc := range o.Scopes {
			d := dueScope{it.ID, sc.ID}
			at, auto, ok := s.dueAt(entry, records, o, sc, d)
			if !ok || at.After(now) {
				continue
			}
			listed[d] = true
			if auto {
				tries = append(tries, d)
			} else {
				due = append(due, d)
			}
		}
	}
	due = append(due, tries...)
	discarded := map[dueScope]bool{}
	// The workers only plan; this goroutine alone takes their outcomes, so crewNotBefore stays under crewMu.
	outcomes := make(chan planned)
	for next, running := 0, 0; ; {
		for ; running < planSlots && next < len(due) && ctx.Err() == nil; next, running = next+1, running+1 {
			go func(d dueScope, try triedPlan) {
				wrote, lost, err := s.planScope(ctx, d, &try)
				outcomes <- planned{d, wrote, lost, err, try}
			}(due[next], s.unsavedTries[due[next]])
		}
		if running == 0 {
			break
		}
		p := <-outcomes
		running--
		delete(s.crewNotBefore, p.d)
		if p.err != nil {
			fmt.Fprintf(os.Stderr, "admiral: crew notes item %s scope %s: could not finish saving the plan: %v\n",
				p.d.item, p.d.scope, withoutPath(p.err))
			if s.crewNotBefore == nil {
				s.crewNotBefore = map[dueScope]time.Time{}
			}
			s.crewNotBefore[p.d] = s.now().Add(planAgain)
		}
		// A plan that reached the item is counted there, whatever failed after it.
		switch {
		case p.err == nil || p.wrote:
			delete(s.unsavedTries, p.d)
		case p.try.base != "":
			if s.unsavedTries == nil {
				s.unsavedTries = map[dueScope]triedPlan{}
			}
			s.unsavedTries[p.d] = p.try
		}
		discarded[p.d] = p.lost
		if p.wrote {
			s.Refresh() // each plan shows as it is made, not when the slowest is done
		}
	}
	if ctx.Err() != nil {
		return 0, false
	}
	now = s.now()
	sooner := func(d time.Duration) {
		if wait == 0 || d < wait {
			wait = d
		}
	}
	if at, ok := s.nextDrain(); ok {
		if left := at.Sub(now); left > 0 {
			sooner(left)
		} else {
			again = true
		}
	}
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	for _, it := range openCrewItems(s.Home) {
		o, _ := it.CrewObject()
		entry := readQueueEntry(s.Home, o.Fleet, it.ID)
		for _, sc := range o.Scopes {
			d := dueScope{it.ID, sc.ID}
			at, _, ok := s.dueAt(entry, records, o, sc, d)
			if !ok {
				continue
			}
			switch left := at.Sub(now); {
			case left > 0:
				sooner(left)
			case !listed[d] || discarded[d]:
				again = true
			default:
				sooner(planAgain) // planned and still queued: its queue entry could not be written
			}
		}
	}
	return wait, again
}

// queueOutdated makes the item's queue entry name its out of date scopes, and gives the entry.
func (s *Service) queueOutdated(itemID string, o CrewObject, records *changeRecords, now time.Time) queueEntry {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, o.Fleet, itemID)
	changed, waiting := false, false
	for id := range entry.Scopes {
		if !slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == id }) {
			delete(entry.Scopes, id)
			changed = true
		}
	}
	for _, sc := range o.Scopes {
		if !outdated(records, o, sc) {
			if _, ok := entry.Scopes[sc.ID]; ok {
				delete(entry.Scopes, sc.ID)
				changed = true
			}
			continue
		}
		waiting = true
		if q := entry.Scopes[sc.ID]; q.Failed != "" {
			if stuck(entry, records, o, sc) == "" {
				entry.set(sc.ID, queuedScope{First: now}) // what could not be saved has changed
				entry.Last, changed = now, true
			}
			continue
		}
		// A working scope with no record is due at once; an edit nobody has read yet waits like a new note.
		if _, ok := entry.Scopes[sc.ID]; !ok && sc.State != scopeWorking {
			entry.arrive([]string{sc.ID}, now)
			changed = true
		}
	}
	var err error
	switch {
	case !waiting:
		if err = os.Remove(queuePath(s.Home, o.Fleet, itemID)); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	case changed:
		err = writeQueueEntry(s.Home, o.Fleet, itemID, entry)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: its queue entry: %v\n", itemID, err)
	}
	return entry
}

// ask puts a plan's prompt to the fleet's model, and logs a failed call by its kind alone: its detail and the prompt
// hold note text.
func (s *Service) ask(fleetKey string, d dueScope) crewplan.Ask {
	call := func(ctx context.Context, prompt string, schema []byte) (map[string]any, error) {
		if s.Choose == nil {
			return nil, errors.New("no model to choose from")
		}
		choice, err := s.Choose(fleetKey)
		if err != nil {
			return nil, err
		}
		run := s.Judge
		if run == nil {
			run = judge.Run
		}
		reply, err := run(ctx, choice, judge.Call{Kind: judge.Lookout, Prompt: prompt, Schema: schema,
			BudgetUSD: crewJudgeBudgetUSD, Timeout: CrewJudgeTimeout})
		return reply.Fields, err
	}
	return func(ctx context.Context, prompt string, schema []byte) (map[string]any, error) {
		fields, err := call(ctx, prompt, schema)
		if err != nil && ctx.Err() == nil {
			kind, f := "not run", (*judge.Failure)(nil)
			if errors.As(err, &f) {
				kind = string(f.Kind)
			}
			fmt.Fprintf(os.Stderr, "admiral: crew notes item %s scope %s: model call failed: %s\n", d.item, d.scope, kind)
		}
		return fields, err
	}
}

// withoutPath is err with no file path, which the log must not hold.
func withoutPath(err error) error {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}

// planScope plans one scope and saves the plan, unless its notes changed meanwhile, which lost says. No lock an answer
// or a report needs is held while the model runs. try is filled for an automatic try, for the caller to keep if the
// save fails.
func (s *Service) planScope(ctx context.Context, d dueScope, try *triedPlan) (wrote, lost bool, err error) {
	it, ok := openCrewNotes(s.Home, d.item)
	if !ok {
		return false, false, nil
	}
	o, _ := it.CrewObject()
	at := slices.IndexFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == d.scope })
	if at < 0 {
		return false, false, nil
	}
	plan := crewplan.Make(ctx, planInput(&changeRecords{home: s.Home}, o, o.Scopes[at]), s.ask(o.Fleet, d))
	if ctx.Err() != nil {
		return false, false, nil // a run cut short is made again at the next start
	}

	var emptied string
	defer func() { // runs after the locks are free, as the drain takes them
		if emptied != "" {
			s.drainOverflow(emptied, true)
		}
	}()
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if it, ok = openCrewNotes(s.Home, d.item); !ok {
		return false, false, nil
	}
	o, _ = it.CrewObject()
	at = slices.IndexFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == d.scope })
	if at < 0 {
		return false, false, nil
	}
	sc := &o.Scopes[at]
	if crewplan.Fingerprint(planInput(&changeRecords{home: s.Home}, o, *sc)) != plan.Base {
		s.replanLater(o.Fleet, d)
		return false, true, nil
	}
	automatic, tries := sc.State != scopeWorking, 0
	if sc.Base == plan.Base {
		tries = sc.Tries
		if automatic && try.base == plan.Base {
			tries = try.tries
		}
	}
	next := triedPlan{base: plan.Base, tries: tries + 1}
	if next.tries <= len(retryAfter) {
		at := s.now().Add(retryAfter[next.tries-1])
		next.retryAt = &at
	}
	if automatic {
		*try = next
	}
	if nothingToDo(o, sc.noteScope(), plan) {
		o.Scopes = slices.Delete(o.Scopes, at, at+1)
		if len(o.Scopes) == 0 && len(o.Notes) == 0 {
			if err := s.closeCrewItem(o, d.item, nil); err != nil {
				return false, false, err
			}
			emptied = o.Fleet
		} else {
			b, err := withCrewObject(it, o)
			if err != nil {
				return false, false, err
			}
			if err := writeCrewItem(s.Home, d.item, b); err != nil {
				return false, false, err
			}
		}
		return true, false, dequeue(s.Home, o, d)
	}
	sc.forgetTries()
	if plan.Cause != "" {
		sc.Cause, sc.Tries, sc.RetryAt = plan.Cause, next.tries, next.retryAt
	}
	logNoPlan := func() {
		if sc.Cause != "" {
			fmt.Fprintf(os.Stderr, "admiral: crew notes item %s scope %s: no plan: %s, try %d\n", d.item, d.scope, sc.Cause, sc.Tries)
		}
	}
	sc.State, sc.Error, sc.Basis, sc.Plan, sc.Base = plan.State, plan.Error, plan.Basis, plan.Revision, plan.Base
	sc.Before, sc.After, sc.Limit, sc.Changes = plan.Before, plan.After, plan.Limit, plan.Changes
	if sc.State == scopeReady {
		sc.Tidy, sc.Tidied = false, sc.Tidy || sc.Tidied
	}
	b, err := withCrewObject(it, o)
	if err != nil {
		return false, false, err
	}
	if len(b) > maxItem {
		if len(o.Scopes) > 1 {
			err := s.evictScope(it, o, at)
			return err == nil, false, err
		}
		if len(o.Notes) > 1 {
			err := s.planInParts(it, o, at)
			return err == nil, true, err
		}
		why := planTooBig
		if len(savedNotes(s.Home, o.Fleet, sc.noteScope())) == 0 {
			why = proposalTooBig
		}
		sc.State, sc.Error, sc.Changes = scopeFailed, why, []crewplan.Change{}
		sc.Plan, sc.Basis = "", ""
		sc.Tidy, sc.Tidied = sc.Tidy || sc.Tidied, false
		sc.forgetTries()
		sc.Cause = causeTooBig
		if b, err = withCrewObject(it, o); err != nil {
			return false, false, err
		}
		if len(b) > maxItem {
			logNoPlan()
			err := s.markStuck(o.Fleet, d, why, plan.Base)
			return err == nil, false, err
		}
	}
	logNoPlan()
	if err := writeCrewItem(s.Home, d.item, b); err != nil {
		return false, false, err
	}
	return true, false, dequeue(s.Home, o, d)
}

// nothingToDo says a checked scope has no proposal and no change, so there is nothing to show for it.
func nothingToDo(o CrewObject, scope NoteScope, plan crewplan.Plan) bool {
	return plan.State == scopeReady && plan.Error == "" &&
		!slices.ContainsFunc(plan.Changes, func(c crewplan.Change) bool { return c.Action != "skip" }) &&
		!slices.ContainsFunc(o.Notes, func(n CrewNote) bool { return scopeOf(n) == scope })
}

// markStuck records in the queue a failure the item has no room for, so the model is not asked the same again.
func (s *Service) markStuck(fleetKey string, d dueScope, why, base string) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, fleetKey, d.item)
	entry.set(d.scope, queuedScope{First: s.now(), Failed: why, Base: base})
	return writeQueueEntry(s.Home, fleetKey, d.item, entry)
}

const (
	planTooBig     = "These notes are too many to plan together. Remove some saved notes on the Crew page, then Retry."
	proposalTooBig = "This note is too large to plan. Remove this item from the inbox to clear it."
)

// planInParts leaves the later half of the only scope's proposals waiting, to come up once the first part is accepted.
// The caller holds proposalMu.
func (s *Service) planInParts(it Item, o CrewObject, at int) error {
	state, err := loadCrewState(s.Home, o.Fleet)
	if err != nil {
		return err
	}
	half := (len(o.Notes) + 1) / 2
	// The later half goes ahead of what already waits, which is newer.
	state.Overflow = dedupeNotes(slices.Concat(sourced(it.ID, o, o.Notes[half:]), state.Overflow))
	if err := writeCrewState(s.Home, o.Fleet, state); err != nil {
		return err
	}
	sc := &o.Scopes[at]
	tidy := sc.Tidy || sc.Tidied
	o.replan(sc)
	o.Notes, sc.Tidy, sc.Tidied = o.Notes[:half], tidy, false
	b, err := withCrewObject(it, o)
	if err != nil {
		return err
	}
	return writeQueuedCrewNotes(s.Home, o.Fleet, it.ID, b, []string{sc.ID}, s.now(), true)
}

// dequeue takes the scope off the item's queue entry, and drops an entry with nothing left to wait for.
func dequeue(home string, o CrewObject, d dueScope) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(home, o.Fleet, d.item)
	delete(entry.Scopes, d.scope)
	if !slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.State == scopeWorking }) && len(entry.Scopes) == 0 {
		err := os.Remove(queuePath(home, o.Fleet, d.item))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeQueueEntry(home, o.Fleet, d.item, entry)
}

// evictScope moves a scope whose plan has no room on the item to the fleet's overflow, proposals and tidy alike. The
// overflow is written first, so a crash repeats a proposal and loses none. The caller holds proposalMu.
func (s *Service) evictScope(it Item, o CrewObject, at int) error {
	sc := o.Scopes[at]
	state, err := loadCrewState(s.Home, o.Fleet)
	if err != nil {
		return err
	}
	kept, out := []CrewNote{}, []CrewNote{}
	for _, n := range o.Notes {
		if scopeOf(n) == sc.noteScope() {
			out = append(out, n)
		} else {
			kept = append(kept, n)
		}
	}
	state.Overflow = dedupeNotes(slices.Concat(state.Overflow, sourced(it.ID, o, out)))
	if sc.Tidy || sc.Tidied {
		state.Tidies = dedupeScopes(append(state.Tidies, sc.noteScope()))
	}
	if err := writeCrewState(s.Home, o.Fleet, state); err != nil {
		return err
	}
	o.Notes, o.Scopes = kept, slices.Delete(o.Scopes, at, at+1)
	b, err := withCrewObject(it, o)
	if err != nil {
		return err
	}
	if err := writeCrewItem(s.Home, it.ID, b); err != nil {
		return err
	}
	return dequeue(s.Home, o, dueScope{it.ID, sc.ID})
}

// replanLater restarts the quiet time of a scope whose plan was thrown away, so a file edited again and again is not
// planned back to back.
func (s *Service) replanLater(fleetKey string, d dueScope) {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, fleetKey, d.item)
	entry.Last = s.now()
	entry.set(d.scope, queuedScope{First: entry.Last})
	if err := writeQueueEntry(s.Home, fleetKey, d.item, entry); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: not queued: %v\n", d.item, err)
	}
}

// serveRetry plans again, at once, every scope of the item whose model run failed. The answer is small, since a relay
// caps it and the item can be large.
func (s *Service) serveRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	again, err := s.retryPlans(id)
	if err != nil {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	s.Refresh()
	s.KickCrewCheck()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "scopes": again})
}

func (s *Service) retryPlans(id string) ([]string, error) {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	it, err := s.open(AdmiralSession, id)
	if err != nil {
		return nil, err
	}
	if it.Kind != KindCrewNotes {
		return nil, invalid("item %s is a %s, not crew notes", id, it.Kind)
	}
	o, _ := it.CrewObject()
	again := []string{}
	entry, records := readQueueEntry(s.Home, o.Fleet, id), &changeRecords{home: s.Home}
	for i := range o.Scopes {
		if sc := &o.Scopes[i]; sc.State == scopeFailed || sc.State == scopeReady && sc.Error != "" ||
			stuck(entry, records, o, *sc) != "" {
			sc.State, sc.Error = scopeWorking, ""
			sc.forgetTries()
			again = append(again, sc.ID)
		}
	}
	if len(again) == 0 {
		return again, nil
	}
	b, replan, err := fitCrewItem(&o, func(o CrewObject) ([]byte, error) { return withCrewObject(it, o) })
	if err != nil {
		return nil, err
	}
	return again, writeQueuedCrewNotes(s.Home, o.Fleet, id, b, append(slices.Clone(again), replan...), s.now(), true)
}

// tidyScopes is every scope of the fleet's crew with two saved notes or more.
func tidyScopes(home, fleetKey string) []NoteScope {
	memory := filepath.Join(home, "fleets", fleetKey, "crew", "memory")
	members, _ := os.ReadDir(memory)
	var out []NoteScope
	add := func(scope NoteScope) {
		if len(savedNotes(home, fleetKey, scope)) >= 2 {
			out = append(out, scope)
		}
	}
	for _, m := range members {
		if !crew.ValidName(m.Name()) {
			continue
		}
		add(NoteScope{m.Name(), "fleet", ""})
		var ignored []crew.Diagnostic
		_, repos := crew.MemberNotes(memory, m.Name(), &ignored)
		for _, slug := range slices.Sorted(maps.Keys(repos)) {
			add(NoteScope{m.Name(), "repo", slug})
		}
	}
	return out
}

// tidy marks the scopes to be tidied on the fleet's open crew notes item, opening one if there is none. One the item
// has no room for waits in the fleet's crew state.
func (s *Service) tidy(fleet FleetInfo) (id string, scopes int, err error) {
	found := tidyScopes(s.Home, fleet.Key)
	if len(found) == 0 {
		return "", 0, nil
	}
	id, err = mergeCrewNotes(s.Home, fleet, s.now, crewMerge{tidies: found})
	if err != nil {
		return "", 0, err
	}
	return id, len(found), nil
}

// MigrateCrewPlans gives the notes of open crew notes items the scopes they lack, and closes each waiting consolidation
// item, whose fleet's notes are tidied instead. A second call changes nothing.
func (s *Service) MigrateCrewPlans() error {
	var errs []error
	func() {
		proposalMu.Lock()
		defer proposalMu.Unlock()
		for _, it := range openCrewItems(s.Home) {
			if err := s.migrateItem(it); err != nil {
				errs = append(errs, fmt.Errorf("crew notes item %s: %w", it.ID, err))
			}
		}
	}()
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return errors.Join(errs...)
	}
	var old []Item
	for _, it := range scanShip(dir, AdmiralSession) {
		if it.Kind == kindConsolidation && !Answered(dir, it.ID) {
			old = append(old, it)
		}
	}
	dir.Close()
	for _, it := range old {
		c, ok := it.consolidation()
		if !ok {
			continue
		}
		fleet := s.fleetInfo(c.Fleet)
		// Tidied before the item closes, so a crash between the two tidies again.
		if _, _, err := s.tidy(fleet); err != nil {
			errs = append(errs, err)
			continue
		}
		_, err := s.RemoveItem(AdmiralSession, it.ID)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// migrateItem holds an unplanned item to the room rule of a merge before it adds the scopes. The caller holds
// proposalMu.
func (s *Service) migrateItem(it Item) error {
	o, _ := it.CrewObject()
	state, err := loadCrewState(s.Home, o.Fleet)
	if err != nil {
		return err
	}
	for _, n := range slices.Concat(o.Notes, o.Dismissed) {
		state.LastID = max(state.LastID, idNumber(n.ID))
	}
	planned := func(n CrewNote) bool {
		return slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.noteScope() == scopeOf(n) })
	}
	var have, missing []CrewNote
	for _, n := range o.Notes {
		if planned(n) {
			have = append(have, n)
		} else {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return writeCrewState(s.Home, o.Fleet, state)
	}
	canonicalRepos(s.Home, o.Fleet, o, crewState{Overflow: have}, missing, nil)
	item := func(o CrewObject) ([]byte, error) { return withCrewObject(it, o) }
	o.Notes = slices.Clone(have)
	b, err := item(o)
	if err != nil {
		return err
	}
	size := len(b)
	var out []CrewNote
	for _, n := range missing {
		cost := rowSize(&o, n)
		if len(out) > 0 || size+cost > maxProposalBytes && len(o.Notes) > 0 {
			out = append(out, n)
			continue
		}
		size += cost
		o.Notes = append(o.Notes, n)
		o.working(n)
	}
	state.Overflow = dedupeNotes(slices.Concat(state.Overflow, sourced(it.ID, o, out)))
	if err := writeCrewState(s.Home, o.Fleet, state); err != nil {
		return err
	}
	b, _, err = fitCrewItem(&o, item)
	if err != nil {
		return err
	}
	return writeCrewItem(s.Home, it.ID, b)
}

func (s *Service) fleetInfo(key string) FleetInfo {
	if s.Fleet != nil {
		if f, ok := s.Fleet(key); ok {
			return f
		}
	}
	return FleetInfo{Key: key, Name: key}
}
