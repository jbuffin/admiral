package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/jbuffin/admiral/internal/allowrules"
)

// crewQueueMu is held while an item is queued and written, so the job never takes the entry of an item not yet written for a leftover.
var crewQueueMu sync.Mutex

func queueDir(home, fleetKey string) string { return filepath.Join(home, "crew-check", fleetKey) }

// enqueueCrewRun records that the item waits for its check; the file's name is all the job reads.
func enqueueCrewRun(home, fleetKey, itemID string) error {
	dir := queueDir(home, fleetKey)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := writeTemp(dir, ".entry-*", []byte("{}"))
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // no-op after the rename
	return os.Rename(tmp, filepath.Join(dir, itemID+".json"))
}

// KickCrewCheck never blocks.
func (s *Service) KickCrewCheck() {
	select {
	case s.crewKick() <- struct{}{}:
	default:
	}
}

func (s *Service) crewKick() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.crewQueued == nil {
		s.crewQueued = make(chan struct{}, 1)
	}
	return s.crewQueued
}

func (s *Service) crewLoop(ctx context.Context) {
	kick := s.crewKick()
	s.KickCrewCheck() // runs left queued by the last Admiral
	for {
		select {
		case <-kick:
			s.CheckCrewQueue(ctx)
		case <-ctx.Done():
			return
		}
	}
}

// CheckCrewQueue works what is queued, one fleet at a time and each fleet's oldest run first.
func (s *Service) CheckCrewQueue(ctx context.Context) {
	s.crewMu.Lock()
	defer s.crewMu.Unlock()
	for _, run := range queuedCrewRuns(s.Home) {
		if ctx.Err() != nil {
			return
		}
		if err := s.checkCrewRun(ctx, run); err != nil {
			fmt.Fprintf(os.Stderr, "admiral: %s item %s stays queued: %v\n", run.item.Kind, run.item.ID, err)
		}
	}
}

type queuedCrewRun struct {
	item  Item
	entry string // its queue file
}

// queuedCrewRuns is the queued runs in the order to work them; an entry with no open item behind it is dropped.
func queuedCrewRuns(home string) []queuedCrewRun {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	var out []queuedCrewRun
	fleets, _ := os.ReadDir(filepath.Join(home, "crew-check"))
	for _, fleet := range fleets {
		entries, _ := os.ReadDir(queueDir(home, fleet.Name()))
		var runs []queuedCrewRun
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), ".json")
			if !ok {
				continue
			}
			entry := filepath.Join(queueDir(home, fleet.Name()), e.Name())
			if it, ok := openAdmiralItem(home, id, KindCrewNotes, KindConsolidation); ok {
				runs = append(runs, queuedCrewRun{it, entry})
			} else {
				_ = os.Remove(entry)
			}
		}
		sort.Slice(runs, func(i, j int) bool { return before(runs[i].item, runs[j].item) })
		out = append(out, runs...)
	}
	return out
}

// openCrewNotes is the unanswered crew notes item id, if there is one.
func openCrewNotes(home, id string) (Item, bool) { return openAdmiralItem(home, id, KindCrewNotes) }

// openAdmiralItem is Admiral's unanswered item id, if it has one of those kinds.
func openAdmiralItem(home, id string, kinds ...string) (Item, bool) {
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return Item{}, false
	}
	defer dir.Close()
	it, err := ReadItem(dir, AdmiralSession, id)
	return it, err == nil && slices.Contains(kinds, it.Kind) && !Answered(dir, id)
}

// checkCrewRun labels the item's processing notes and takes it off the queue. An item with none was already rewritten.
func (s *Service) checkCrewRun(ctx context.Context, run queuedCrewRun) error {
	it, entry := run.item, run.entry
	if it.Kind == KindConsolidation {
		return s.checkConsolidation(ctx, run)
	}
	o, _ := it.CrewObject()
	if !slices.ContainsFunc(o.Notes, isProcessing) {
		return s.dequeueCrewNotes(it.ID, entry)
	}
	recheck(s.Home, o.Fleet, it, o.Notes)
	// Outside answerMu, so an answer never waits on the check.
	judged := s.judgeNotes(ctx, o.Fleet, it, o.Notes)
	if err := ctx.Err(); err != nil {
		return err // a check cut short is run again at the next start
	}
	if judged != nil {
		fmt.Fprintf(os.Stderr, "admiral: crew notes item %s: the rest is not checked: %v\n", it.ID, judged)
	}
	for i := range o.Notes {
		if o.Notes[i].Check == "" {
			o.Notes[i].Check = checkNotChecked
		}
	}
	if err := s.rewriteCrewNotes(it.ID, o.Notes); err != nil {
		return err
	}
	if err := s.dequeueCrewNotes(it.ID, entry); err != nil {
		return err
	}
	s.Refresh()
	return nil
}

// dequeueCrewNotes takes the item off the queue, unless a run merged proposals into it since its check began.
func (s *Service) dequeueCrewNotes(id, entry string) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	if it, ok := openCrewNotes(s.Home, id); ok {
		if o, _ := it.CrewObject(); slices.ContainsFunc(o.Notes, isProcessing) {
			s.KickCrewCheck()
			return nil
		}
	}
	return os.Remove(entry)
}

// rewriteCrewNotes puts the labels of checked on the item's notes, unless the item was answered or is gone.
func (s *Service) rewriteCrewNotes(id string, checked []CrewNote) error {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	// A run may have merged into the item during the check, so the labels go on the item as it is now.
	proposalMu.Lock()
	defer proposalMu.Unlock()
	it, ok := openCrewNotes(s.Home, id)
	if !ok {
		return nil
	}
	o, _ := it.CrewObject()
	labeled := o
	labeled.Notes = slices.Clone(o.Notes)
	for i := range labeled.Notes {
		n := &labeled.Notes[i]
		if at := slices.IndexFunc(checked, func(c CrewNote) bool { return c.ID == n.ID }); at >= 0 {
			c := checked[at]
			n.Check, n.CheckRef, n.CheckItem, n.Status = c.Check, c.CheckRef, c.CheckItem, statusChecked
		}
	}
	labeled.OverCap = checkNotes(s.Home, o.Fleet, it, slices.Clone(labeled.Notes))
	b, err := withCrewObject(it, labeled)
	if err != nil {
		return err
	}
	if len(b) > maxItem {
		// Left processing, the rows could not be answered and every pass would judge them again. Without refs this is
		// no longer than the item on disk.
		for i := range o.Notes {
			n := &o.Notes[i]
			if isProcessing(*n) && slices.ContainsFunc(checked, func(c CrewNote) bool { return c.ID == n.ID }) {
				n.Check, n.CheckRef, n.CheckItem, n.Status = checkNotChecked, "", "", statusChecked
			}
		}
		if b, err = withCrewObject(it, o); err != nil {
			return err
		}
	}
	// An item past the read cap leaves the inbox, with every run's proposals.
	if len(b) > maxItem {
		return fmt.Errorf("inbox: its labels would take the item past %d bytes", maxItem)
	}
	return allowrules.WriteFile(filepath.Join(s.Home, "inbox", AdmiralSession, id+".json"), b)
}

func withCrewObject(it Item, o CrewObject) ([]byte, error) {
	object, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	it.fields[KindCrewNotes] = object
	return json.Marshal(it.fields)
}

// writeTemp writes b to a new dot file in dir, which no scan takes for an item or a queue entry, and returns its path.
func writeTemp(dir, pattern string, b []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}
