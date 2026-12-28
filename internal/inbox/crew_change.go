package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/savefile"
)

// A change record is written before the notes files are swapped, so a crash leaves what was meant to happen.
const (
	changeAccepting = "accepting"
	changeAccepted  = "accepted"
	changeUndoing   = "undoing"
	changeUndone    = "undone"
)

// writtenLine is a saved note an accept wrote: every ship it came from, and the lines it took the place of.
type writtenLine struct {
	Line   string   `json:"line"`
	Ships  []string `json:"ships"`
	Before []string `json:"before"`
}

type changedScope struct {
	crewapi.NoteSwap
	Tidy  bool          `json:"tidy,omitempty"`
	Lines []writtenLine `json:"lines"`
}

// crewChange is one accept: what it did to each notes file and what it took off the item, to finish or undo it.
type crewChange struct {
	Item  string    `json:"item"`
	Fleet string    `json:"fleet"`
	At    time.Time `json:"at"`
	// How many of the plans' changes it applied, counting the ones that only remove.
	Changes int                       `json:"changes"`
	State   string                    `json:"state"`
	Ship    string                    `json:"ship"`
	Scopes  []changedScope            `json:"scopes"`
	Notes   []CrewNote                `json:"notes"` // the proposals the accept answered
	Answer  map[string]crewNoteAnswer `json:"answer"`
	// What the accept did not name moves to the fleet's open item as it was.
	Carry      []CrewScope `json:"carry,omitempty"`
	CarryNotes []CrewNote  `json:"carry_notes,omitempty"`
}

func changePath(home, fleetKey, itemID string) string {
	return filepath.Join(home, "crew-changes", fleetKey, itemID+".json")
}

func writeChange(home string, c crewChange) error {
	path := changePath(home, c.Fleet, c.Item)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return savefile.Write(path, b, savefile.Options{Sync: true})
}

func readChange(path string) (c crewChange, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// itemChange is the change record of an item, whichever fleet's it is.
func itemChange(home, itemID string) (crewChange, bool, error) {
	fleets, err := os.ReadDir(filepath.Join(home, "crew-changes"))
	if errors.Is(err, fs.ErrNotExist) {
		return crewChange{}, false, nil
	}
	if err != nil {
		return crewChange{}, false, err
	}
	for _, f := range fleets {
		if !f.IsDir() {
			continue
		}
		c, err := readChange(changePath(home, f.Name(), itemID))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return c, err == nil, err
	}
	return crewChange{}, false, nil
}

// changeRecords reads a fleet's accepted changes once, when first needed, for one request.
type changeRecords struct {
	home     string
	accepted map[string][]crewChange // by fleet
}

func (r *changeRecords) of(fleetKey string) []crewChange {
	if changes, ok := r.accepted[fleetKey]; ok {
		return changes
	}
	dir := filepath.Join(r.home, "crew-changes", fleetKey)
	files, _ := os.ReadDir(dir)
	var changes []crewChange
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		if c, err := readChange(filepath.Join(dir, f.Name())); err == nil && c.State == changeAccepted {
			changes = append(changes, c)
		}
	}
	if r.accepted == nil {
		r.accepted = map[string][]crewChange{}
	}
	r.accepted[fleetKey] = changes
	return changes
}

// acceptedShips is, for each line accepts have written to the scope, every ship it came from. A record that
// can't be read is left out, so it never stops a plan.
func (r *changeRecords) acceptedShips(fleetKey string, scope NoteScope) map[string][]string {
	ships := map[string][]string{}
	for _, c := range r.of(fleetKey) {
		for _, s := range c.Scopes {
			if s.Member != scope.Member || s.Repo != scope.Repo {
				continue
			}
			for _, l := range s.Lines {
				for _, ship := range l.Ships {
					if !slices.Contains(ships[l.Line], ship) {
						ships[l.Line] = append(ships[l.Line], ship)
					}
				}
			}
		}
	}
	return ships
}

// records is one outcome per proposal, with its answer's decision unless decision names another.
func (c crewChange) records(decision string) []outcomes.Record {
	recs := make([]outcomes.Record, 0, len(c.Notes))
	for _, n := range c.Notes {
		verb := decision
		if verb == "" {
			verb = c.Answer[n.ID].Decision
		}
		recs = append(recs, notesRecord(Item{ID: c.Item}, CrewObject{Ship: c.Ship}, n, verb))
	}
	return recs
}

// swaps is the record's files going forward, or back again for an undo.
func (c crewChange) swaps(undo bool) []crewapi.NoteSwap {
	swaps := make([]crewapi.NoteSwap, 0, len(c.Scopes))
	for _, s := range c.Scopes {
		swap := s.NoteSwap
		if undo {
			swap.From, swap.To = swap.To, swap.From
		}
		swaps = append(swaps, swap)
	}
	return swaps
}

// landed says whether the files show the swap was made: one that was to change holds its new text, or none
// was to change.
func (s *Service) landed(c crewChange, undo bool) (bool, error) {
	changes := false
	for _, swap := range c.swaps(undo) {
		if sameNotes(swap.From, swap.To) {
			continue
		}
		changes = true
		cur, err := crewapi.ReadNotes(s.Home, c.Fleet, swap.Member, swap.Repo)
		if err != nil {
			return false, err
		}
		if sameNotes(cur, swap.To) {
			return true, nil
		}
	}
	return !changes, nil
}

func sameNotes(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SettleCrewNotes finishes or forgets every accept and undo a stopped Admiral left halfway. Call it at
// startup, with Fleet set, before anything reads the notes files.
func (s *Service) SettleCrewNotes() error {
	if err := crewapi.RecoverNotes(s.Home); err != nil {
		s.settleLater(true)
		return err
	}
	paths, err := filepath.Glob(filepath.Join(s.Home, "crew-changes", "*", "*.json"))
	if err != nil {
		s.settleLater(true)
		return err
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	var failed []error
	for _, path := range paths {
		c, err := readChange(path)
		if err == nil {
			_, err = s.settle(c)
		}
		failed = append(failed, err)
	}
	err = errors.Join(failed...)
	s.settleLater(err != nil)
	return err
}

// settleLater has the crew loop settle again after a wait, or says nothing is left to.
func (s *Service) settleLater(failed bool) {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	s.settleAt = time.Time{}
	if failed {
		s.settleAt = s.now().Add(planAgain)
	}
}

func (s *Service) retrySettle() {
	s.drainMu.Lock()
	due := !s.settleAt.IsZero() && !s.settleAt.After(s.now())
	s.drainMu.Unlock()
	if !due {
		return
	}
	if err := s.SettleCrewNotes(); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes not settled: %v\n", err)
	}
}

// settle brings a record that is halfway to a rest, and gives it as it then stands; a forgotten one has no
// state. The caller holds answerMu and proposalMu.
func (s *Service) settle(c crewChange) (crewChange, error) {
	switch c.State {
	case changeAccepting:
		dir, err := openShipDir(s.Home, AdmiralSession)
		if err != nil {
			return c, err
		}
		answered := Answered(dir, c.Item)
		dir.Close()
		if answered {
			return s.finishAccept(c)
		}
		landed, err := s.landed(c, false)
		if err != nil {
			return c, err
		}
		if !landed {
			// The item is still open with every proposal on it.
			return crewChange{}, os.Remove(changePath(s.Home, c.Fleet, c.Item))
		}
		if err := s.finishSwap(c, false); err != nil {
			return c, err
		}
		if err := s.carryFromItem(&c); err != nil {
			return c, err
		}
		if err := s.answerChange(c); err != nil {
			return c, err
		}
		return s.finishAccept(c)
	case changeUndoing:
		restored, err := s.landed(c, true)
		if err != nil {
			return c, err
		}
		accepted, err := s.landed(c, false)
		if err != nil {
			return c, err
		}
		// A file edited since the swap matches neither: adding the proposals again is the side that loses nothing.
		if !restored && accepted {
			c.State = changeAccepted
			return c, writeChange(s.Home, c)
		}
		if err := s.finishSwap(c, true); err != nil {
			return c, err
		}
		return s.finishUndo(c)
	}
	return c, nil
}

// finishSwap writes the files still at their old text, which only a swap whose journal was lost leaves behind.
func (s *Service) finishSwap(c crewChange, undo bool) error {
	var left []crewapi.NoteSwap
	for _, swap := range c.swaps(undo) {
		if sameNotes(swap.From, swap.To) {
			continue
		}
		cur, err := crewapi.ReadNotes(s.Home, c.Fleet, swap.Member, swap.Repo)
		if err != nil {
			return err
		}
		if sameNotes(cur, swap.From) {
			left = append(left, swap)
		}
	}
	if len(left) == 0 {
		return nil
	}
	return crewapi.SwapNotes(s.Home, c.Fleet, left)
}

// carryFromItem sets what moves on from the item as it now stands, which may have taken proposals since the
// accept, and saves it before the answer closes the item.
func (s *Service) carryFromItem(c *crewChange) error {
	_, o, err := s.unansweredCrewItem(c.Item)
	if err != nil {
		return err
	}
	c.carry(o)
	return writeChange(s.Home, *c)
}

// answerChange publishes the item's answer file. The caller holds answerMu and proposalMu.
func (s *Service) answerChange(c crewChange) error {
	return s.writeAnsweredLocked(AdmiralSession, c.Item, KindCrewNotes, func(Item) (any, []outcomes.Record, error) {
		return crewAnswerFile(c.Item, c.Answer), c.records(""), nil
	})
}

// finishAccept moves what the accept did not name to the open item and marks the record done.
func (s *Service) finishAccept(c crewChange) (crewChange, error) {
	if err := s.moveScopes(c); err != nil {
		return c, err
	}
	c.State = changeAccepted
	return c, writeChange(s.Home, c)
}

// finishUndo puts the proposals back on the open item as waiting ones; the merge joins a proposal already
// there, so doing it twice adds nothing.
func (s *Service) finishUndo(c crewChange) (crewChange, error) {
	var tidies []NoteScope
	for _, sc := range c.Scopes {
		if sc.Tidy {
			scope := NoteScope{Member: sc.Member, Scope: "fleet", Repo: sc.Repo}
			if sc.Repo != "" {
				scope.Scope = "repo"
			}
			tidies = append(tidies, scope)
		}
	}
	if len(c.Notes) > 0 || len(tidies) > 0 {
		m := crewMerge{notes: slices.Clone(c.Notes), tidies: tidies, undone: true}
		if _, err := mergeCrewNotesLocked(s.Home, s.fleetInfo(c.Fleet), s.now, m); err != nil {
			return c, err
		}
	}
	c.State = changeUndone
	if err := writeChange(s.Home, c); err != nil {
		return c, err
	}
	// Recorded here, once, so an undo that startup finishes is recorded too.
	if s.Outcomes != nil {
		for _, r := range c.records("undo") {
			s.Outcomes.Enqueue(r, nil)
		}
	}
	return c, nil
}
