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
)

// crewQueueMu is held while a run is queued and its item published, so the job never takes the entry of an item not yet written for a leftover.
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
			fmt.Fprintf(os.Stderr, "admiral: crew notes item %s stays queued: %v\n", run.item.ID, err)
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
			if it, ok := openCrewNotes(home, id); ok {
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
func openCrewNotes(home, id string) (Item, bool) {
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return Item{}, false
	}
	defer dir.Close()
	it, err := ReadItem(dir, AdmiralSession, id)
	return it, err == nil && it.Kind == KindCrewNotes && !Answered(dir, id)
}

// checkCrewRun labels the item's processing notes and takes the run off the queue. An item with none was already rewritten.
func (s *Service) checkCrewRun(ctx context.Context, run queuedCrewRun) error {
	it, entry := run.item, run.entry
	o, _ := it.CrewObject()
	if !slices.ContainsFunc(o.Notes, func(n CrewNote) bool { return n.Check == checkProcessing }) {
		return os.Remove(entry)
	}
	for i := range o.Notes {
		o.Notes[i].Check, o.Notes[i].CheckRef, o.Notes[i].CheckItem = "", "", ""
	}
	o.OverCap = checkNotes(s.Home, o.Fleet, it, o.Notes)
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
	if err := s.rewriteCrewNotes(it.ID, o); err != nil {
		return err
	}
	if err := os.Remove(entry); err != nil {
		return err
	}
	s.Refresh()
	return nil
}

// rewriteCrewNotes replaces the item's crew object, unless the item was answered or is gone.
func (s *Service) rewriteCrewNotes(id string, o CrewObject) error {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	it, ok := openCrewNotes(s.Home, id)
	if !ok {
		return nil
	}
	object, err := json.Marshal(o)
	if err != nil {
		return err
	}
	it.fields[KindCrewNotes] = object
	b, err := json.Marshal(it.fields)
	if err != nil {
		return err
	}
	dir := filepath.Join(s.Home, "inbox", AdmiralSession)
	tmp, err := writeTemp(dir, ".item-*", b)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // no-op after the rename
	return os.Rename(tmp, filepath.Join(dir, id+".json"))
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
