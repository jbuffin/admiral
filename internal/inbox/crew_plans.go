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
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewplan"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/savefile"
)

// CrewJudgeTimeout is well under the judge's default, because one slow call holds every fleet's later plans.
const CrewJudgeTimeout = 60 * time.Second

const crewJudgeBudgetUSD = 0.25

const (
	scopeWorking = "working"
	scopeReady   = "ready"
	scopeFailed  = "failed"
)

// CrewScope is one scope of a crew notes item with what accepting it would do. A working scope's plan is out of date.
type CrewScope struct {
	ID     string `json:"id"`
	Member string `json:"member"`
	Role   string `json:"role"`
	Scope  string `json:"scope"`
	Repo   string `json:"repo,omitempty"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	Basis  string `json:"basis,omitempty"`
	Plan   string `json:"plan,omitempty"`
	// Base is the fingerprint of what the plan was made from.
	Base    string            `json:"base,omitempty"`
	Before  int               `json:"before"`
	After   int               `json:"after"`
	Limit   int               `json:"limit"`
	Tidy    bool              `json:"tidy,omitempty"`
	Changes []crewplan.Change `json:"changes"`
}

func (sc CrewScope) noteScope() NoteScope { return NoteScope{sc.Member, sc.Scope, sc.Repo} }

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

// working marks the note's scope as out of date and gives its id.
func (o *CrewObject) working(n CrewNote) string {
	sc := o.scope(scopeOf(n), n.Role)
	sc.State = scopeWorking
	return sc.ID
}

// planInput is what a plan of the scope is made from. The plan, the check before it is saved and the check on reading
// it must all use this, or a scope never stops being out of date.
func planInput(home string, o CrewObject, sc CrewScope) crewplan.Input {
	in := crewplan.Input{Member: sc.Member, Where: "fleet", Tidy: sc.Tidy}
	if sc.Scope == "repo" {
		in.Where = "repo " + sc.Repo
	}
	for _, line := range savedNotes(home, o.Fleet, sc.noteScope()) {
		in.Saved = append(in.Saved, crewplan.Saved{Line: "- " + line})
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
func outdated(home string, o CrewObject, sc CrewScope) bool {
	return sc.State == scopeWorking || sc.Base != crewplan.Fingerprint(planInput(home, o, sc))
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

// servedScopes shows a scope whose notes changed since its plan as working, and queues it: a notes file is edited by
// hand or on the Crew page, which tells nobody. It takes no lock an answer holds, so a list can be read under one.
func (s *Service) servedScopes(it Item) Item {
	o, ok := it.CrewObject()
	if !ok || it.Kind != KindCrewNotes || len(o.Scopes) == 0 {
		return it
	}
	if _, err := os.Lstat(filepath.Join(s.Home, "inbox", AdmiralSession, answerName(it.ID))); err == nil {
		return it
	}
	var stale []string
	o.Scopes = slices.Clone(o.Scopes)
	for i := range o.Scopes {
		if sc := &o.Scopes[i]; sc.State != scopeWorking && outdated(s.Home, o, *sc) {
			sc.State = scopeWorking
			stale = append(stale, sc.ID)
		}
	}
	if len(stale) == 0 {
		return it
	}
	s.noticed(o.Fleet, it.ID, stale)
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
		if wait := s.checkCrewQueue(ctx); wait > 0 {
			due = after(wait)
		}
	}
}

// CheckCrewQueue plans every scope that is due, one at a time.
func (s *Service) CheckCrewQueue(ctx context.Context) { s.checkCrewQueue(ctx) }

type dueScope struct{ item, scope string }

// checkCrewQueue also gives how long until the next scope is due, zero when none waits. A scope that is due and could
// not be planned waits for a kick.
func (s *Service) checkCrewQueue(ctx context.Context) (wait time.Duration) {
	s.crewMu.Lock()
	defer s.crewMu.Unlock()
	s.drainOverflow()
	dropLeftoverEntries(s.Home)
	now := s.now()
	var due []dueScope
	for _, it := range openCrewItems(s.Home) {
		o, _ := it.CrewObject()
		entry := s.queueOutdated(it.ID, o, now)
		for _, sc := range o.Scopes {
			if _, ok := entry.Scopes[sc.ID]; (ok || sc.State == scopeWorking) && !entry.due(sc.ID).After(now) {
				due = append(due, dueScope{it.ID, sc.ID})
			}
		}
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return 0
		}
		wrote, err := s.planScope(ctx, d)
		if err != nil {
			fmt.Fprintf(os.Stderr, "admiral: crew notes item %s stays queued: %v\n", d.item, err)
		}
		if wrote {
			s.Refresh() // each plan shows as it is made, not when the slowest is done
		}
	}
	now = s.now()
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	for _, it := range openCrewItems(s.Home) {
		o, _ := it.CrewObject()
		entry := readQueueEntry(s.Home, o.Fleet, it.ID)
		for id := range entry.Scopes {
			if d := entry.due(id).Sub(now); d > 0 && (wait == 0 || d < wait) {
				wait = d
			}
		}
	}
	return wait
}

// queueOutdated makes the item's queue entry name its out of date scopes, and gives the entry.
func (s *Service) queueOutdated(itemID string, o CrewObject, now time.Time) queueEntry {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, o.Fleet, itemID)
	changed, waiting := false, false
	for _, sc := range o.Scopes {
		if !outdated(s.Home, o, sc) {
			if _, ok := entry.Scopes[sc.ID]; ok {
				delete(entry.Scopes, sc.ID)
				changed = true
			}
			continue
		}
		waiting = true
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

// ask puts a plan's prompt to the fleet's model.
func (s *Service) ask(fleetKey string) crewplan.Ask {
	return func(ctx context.Context, prompt string, schema []byte) (map[string]any, error) {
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
}

// planScope plans one scope and saves the plan, unless its notes changed meanwhile. No lock an answer or a report
// needs is held while the model runs.
func (s *Service) planScope(ctx context.Context, d dueScope) (wrote bool, err error) {
	it, ok := openCrewNotes(s.Home, d.item)
	if !ok {
		return false, nil
	}
	o, _ := it.CrewObject()
	at := slices.IndexFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == d.scope })
	if at < 0 {
		return false, nil
	}
	plan := crewplan.Make(ctx, planInput(s.Home, o, o.Scopes[at]), s.ask(o.Fleet))
	if ctx.Err() != nil {
		return false, ctx.Err() // a run cut short is made again at the next start
	}

	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if it, ok = openCrewNotes(s.Home, d.item); !ok {
		return false, nil
	}
	o, _ = it.CrewObject()
	at = slices.IndexFunc(o.Scopes, func(sc CrewScope) bool { return sc.ID == d.scope })
	if at < 0 {
		return false, nil
	}
	sc := &o.Scopes[at]
	if crewplan.Fingerprint(planInput(s.Home, o, *sc)) != plan.Base {
		s.replanLater(o.Fleet, d)
		return false, nil
	}
	sc.State, sc.Error, sc.Basis, sc.Plan, sc.Base = plan.State, plan.Error, plan.Basis, plan.Revision, plan.Base
	sc.Before, sc.After, sc.Limit, sc.Changes = plan.Before, plan.After, plan.Limit, plan.Changes
	labelNotes(&o, sc.noteScope(), plan, savedNotes(s.Home, o.Fleet, sc.noteScope()))
	o.OverCap = overCapScopes(s.Home, o.Fleet, o.Notes)
	b, err := withCrewObject(it, o)
	if err != nil {
		return false, err
	}
	// An item past the read cap leaves the inbox, with every run's proposals.
	if len(b) > maxItem {
		sc.State, sc.Error, sc.Changes = scopeFailed, "The plan is too big to keep with these notes.", []crewplan.Change{}
		labelNotes(&o, sc.noteScope(), crewplan.Plan{}, nil)
		if b, err = withCrewObject(it, o); err != nil {
			return false, err
		}
		if len(b) > maxItem {
			return false, fmt.Errorf("its plan would take the item past %d bytes", maxItem)
		}
	}
	if err := allowrules.WriteFile(filepath.Join(s.Home, "inbox", AdmiralSession, d.item+".json"), b); err != nil {
		return false, err
	}
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, o.Fleet, d.item)
	delete(entry.Scopes, d.scope)
	if !slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.State == scopeWorking }) && len(entry.Scopes) == 0 {
		return true, os.Remove(queuePath(s.Home, o.Fleet, d.item))
	}
	return true, writeQueueEntry(s.Home, o.Fleet, d.item, entry)
}

// replanLater restarts the wait of a scope whose plan was thrown away from its newest note, so a steady stream does not
// plan it back to back.
func (s *Service) replanLater(fleetKey string, d dueScope) {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, fleetKey, d.item)
	now := s.now()
	if entry.Last.IsZero() {
		entry.Last = now
	}
	entry.set(d.scope, queuedScope{First: entry.Last})
	if err := writeQueueEntry(s.Home, fleetKey, d.item, entry); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: not queued: %v\n", d.item, err)
	}
}

// labelNotes fills the fields today's page shows each proposal by, from the plan of its scope.
func labelNotes(o *CrewObject, scope NoteScope, plan crewplan.Plan, lines []string) {
	for i := range o.Notes {
		n := &o.Notes[i]
		if scopeOf(*n) != scope {
			continue
		}
		n.Check, n.CheckRef, n.CheckItem, n.Status = checkNotChecked, "", "", statusChecked
		at := slices.IndexFunc(plan.Changes, func(c crewplan.Change) bool { return slices.Contains(c.Proposals, n.ID) })
		if at < 0 || plan.State != scopeReady {
			continue
		}
		c := plan.Changes[at]
		var saved string
		if len(c.Saved) > 0 {
			saved = c.Saved[0]
		} else {
			saved = c.CoveredBy
		}
		saved = strings.TrimPrefix(saved, "- ")
		// A plan can name a saved note without its date and ship; the page shows the line.
		if at := slices.IndexFunc(lines, func(line string) bool { return crew.NoteFact(line) == saved }); at >= 0 {
			saved = lines[at]
		}
		switch {
		case c.Action == "skip" || c.Action == "drop":
			n.Check, n.CheckRef = checkCovered, saved
		case c.Action != "add" && saved != "":
			n.Check, n.CheckRef = checkExtends, saved
		case plan.Error == "":
			n.Check = checkNew
		}
	}
}

// serveRetry plans again, at once, every scope of the item whose model run failed.
func (s *Service) serveRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.retryPlans(id); err != nil {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	s.Refresh()
	s.KickCrewCheck()
	for _, it := range s.List() {
		if it.Session == AdmiralSession && it.ID == id {
			writeJSON(w, http.StatusOK, it)
			return
		}
	}
	writeError(w, http.StatusNotFound, ErrNotFound.Error())
}

func (s *Service) retryPlans(id string) error {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	it, err := s.open(AdmiralSession, id)
	if err != nil {
		return err
	}
	if it.Kind != KindCrewNotes {
		return invalid("item %s is a %s, not crew notes", id, it.Kind)
	}
	o, _ := it.CrewObject()
	var again []string
	for i := range o.Scopes {
		if sc := &o.Scopes[i]; sc.State == scopeFailed || sc.State == scopeReady && sc.Error != "" {
			sc.State, sc.Error = scopeWorking, ""
			again = append(again, sc.ID)
		}
	}
	if len(again) == 0 {
		return nil
	}
	b, err := withCrewObject(it, o)
	if err != nil {
		return err
	}
	return s.writeAtOnce(o.Fleet, id, b, again)
}

// writeAtOnce writes an item with its scopes queued to be planned without a wait. The caller holds proposalMu.
func (s *Service) writeAtOnce(fleetKey, id string, b []byte, scopes []string) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(s.Home, fleetKey, id)
	for _, scope := range scopes {
		entry.set(scope, queuedScope{First: s.now(), Now: true})
	}
	if err := writeQueueEntry(s.Home, fleetKey, id, entry); err != nil {
		return err
	}
	return allowrules.WriteFile(filepath.Join(s.Home, "inbox", AdmiralSession, id+".json"), b)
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

// tidy marks the scopes to be tidied on the fleet's open crew notes item, opening one if there is none.
func (s *Service) tidy(fleet FleetInfo) (id string, scopes int, err error) {
	found := tidyScopes(s.Home, fleet.Key)
	if len(found) == 0 {
		return "", 0, nil
	}
	proposalMu.Lock()
	defer proposalMu.Unlock()
	dir := filepath.Join(s.Home, "inbox", AdmiralSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	id, _, obj := openCrewNotesItem(dir, fleet.Key)
	fields := map[string]json.RawMessage{}
	if it, ok := openCrewNotes(s.Home, id); ok {
		fields = it.fields
	} else {
		at := s.now().UTC()
		opened := at.Format(time.RFC3339Nano)
		id = newCrewNotesID(dir, fleet.Key, opened)
		obj = CrewObject{Fleet: fleet.Key, Opened: opened, Notes: []CrewNote{}}
		b, err := json.Marshal(map[string]any{"version": 1, "id": id, "kind": KindCrewNotes,
			"created": at.Format(time.RFC3339), "title": "Crew notes for " + fleet.Name})
		if err != nil {
			return "", 0, err
		}
		if err := json.Unmarshal(b, &fields); err != nil {
			return "", 0, err
		}
	}
	var marked []string
	for _, scope := range found {
		sc := obj.scope(scope, "")
		sc.Tidy, sc.State = true, scopeWorking
		marked = append(marked, sc.ID)
	}
	b, err := withCrewObject(Item{fields: fields}, obj)
	if err != nil {
		return "", 0, err
	}
	if len(b) > maxItem {
		return "", 0, fmt.Errorf("tidying would take the crew notes item past %d bytes; answer it first", maxItem)
	}
	return id, len(found), s.writeAtOnce(fleet.Key, id, b, marked)
}

// MigrateCrewPlans gives the crew notes items opened before plans their scopes, and closes each waiting consolidation
// item, whose fleet's notes are tidied instead. A second call changes nothing.
func (s *Service) MigrateCrewPlans() error {
	var errs []error
	func() {
		proposalMu.Lock()
		defer proposalMu.Unlock()
		for _, it := range openCrewItems(s.Home) {
			o, _ := it.CrewObject()
			if len(o.Scopes) > 0 {
				continue
			}
			for _, n := range o.Notes {
				o.working(n)
			}
			if len(o.Scopes) == 0 {
				continue
			}
			for i := range o.Notes {
				n := &o.Notes[i]
				n.Check, n.CheckRef, n.CheckItem, n.Status = checkProcessing, "", "", statusProcessing
			}
			b, err := withCrewObject(it, o)
			switch {
			case err != nil:
			case len(b) > maxItem:
				err = fmt.Errorf("crew notes item %s gets no plan: it would pass %d bytes", it.ID, maxItem)
			default:
				err = allowrules.WriteFile(filepath.Join(s.Home, "inbox", AdmiralSession, it.ID+".json"), b)
			}
			errs = append(errs, err)
		}
	}()
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return errors.Join(errs...)
	}
	var old []Item
	for _, it := range scanShip(dir, AdmiralSession) {
		if it.Kind == KindConsolidation && !Answered(dir, it.ID) {
			old = append(old, it)
		}
	}
	dir.Close()
	for _, it := range old {
		c, ok := it.consolidation()
		if !ok {
			continue
		}
		fleet := FleetInfo{Key: c.Fleet, Name: c.Fleet}
		if s.Fleet != nil {
			if f, ok := s.Fleet(c.Fleet); ok {
				fleet = f
			}
		}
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

// crewState is what a fleet's proposals keep outside its items: the last id given, and the proposals no item has room
// for yet.
type crewState struct {
	LastID   int        `json:"last_id"`
	Overflow []CrewNote `json:"overflow,omitempty"`
}

func crewStatePath(home, fleetKey string) string {
	return filepath.Join(home, "crew-overflow", fleetKey+".json")
}

func readCrewState(home, fleetKey string) (crewState, error) {
	var st crewState
	b, err := os.ReadFile(crewStatePath(home, fleetKey))
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	return st, err
}

func writeCrewState(home, fleetKey string, st crewState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := crewStatePath(home, fleetKey)
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return savefile.Write(path, b, savefile.Options{})
}

// drainOverflow puts the proposals that now fit on each fleet's open item, opening one if it was answered.
func (s *Service) drainOverflow() {
	files, _ := os.ReadDir(filepath.Join(s.Home, "crew-overflow"))
	for _, f := range files {
		key, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok {
			continue
		}
		fleet := FleetInfo{Key: key, Name: key}
		if s.Fleet != nil {
			if found, ok := s.Fleet(key); ok {
				fleet = found
			}
		}
		if err := mergeCrewNotes(s.Home, fleet, "", s.now, nil); err != nil {
			fmt.Fprintf(os.Stderr, "admiral: fleet %s: crew notes still waiting for room: %v\n", key, err)
		}
	}
}
