package inbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/crewplan"
)

// moveScopes puts the scopes an accept left alone on the fleet's open item with their plans and proposals as
// they were. One the open item already holds is merged like new proposals instead. A scope moved before is
// found by its proposals' ids, so doing it twice adds nothing. The caller holds proposalMu.
func (s *Service) moveScopes(c crewChange) error {
	if len(c.Carry) == 0 {
		return nil
	}
	fleet := s.fleetInfo(c.Fleet)
	dir := filepath.Join(s.Home, "inbox", AdmiralSession)
	state, err := loadCrewState(s.Home, c.Fleet)
	if err != nil {
		return err
	}
	id, created, obj := openCrewNotesItem(dir, c.Fleet)
	if id == "" {
		at := s.now().UTC()
		opened := at.Format(time.RFC3339Nano)
		id, created = newCrewNotesID(dir, c.Fleet, opened), at.Format(time.RFC3339)
		obj = CrewObject{Fleet: c.Fleet, Opened: opened, Notes: []CrewNote{}}
	}
	there := map[string]bool{}
	for _, n := range slices.Concat(obj.Notes, obj.Dismissed, state.Overflow) {
		there[n.ID] = true
	}
	var moved []string
	var merge crewMerge
	for _, sc := range c.Carry {
		var notes []CrewNote
		held := false
		for _, n := range c.CarryNotes {
			if scopeOf(n) != sc.noteScope() {
				continue
			}
			if there[n.ID] {
				held = true
				continue
			}
			notes = append(notes, n)
		}
		switch {
		case obj.has(sc.noteScope()):
			merge.notes = append(merge.notes, notes...)
			if sc.Tidy && !held {
				merge.tidies = append(merge.tidies, sc.noteScope())
			}
		case len(notes) > 0 || sc.Tidy:
			if sc.Changes == nil {
				sc.Changes = []crewplan.Change{}
			}
			obj.Scopes = append(obj.Scopes, sc)
			obj.Notes = append(obj.Notes, notes...)
			moved = append(moved, sc.ID)
		}
	}
	if len(moved) > 0 {
		if obj.Ship == "" && len(obj.Notes) > 0 {
			first := originOf(CrewObject{}, obj.Notes[0])
			obj.Ship, obj.RunDate = first.Ship, first.RunDate
		}
		obj.OverCap = overCapScopes(s.Home, c.Fleet, obj.Notes)
		item := func(o CrewObject) ([]byte, error) {
			return json.Marshal(map[string]any{"version": 1, "id": id, "kind": KindCrewNotes, "created": created,
				"title": "Crew notes for " + fleet.Name, KindCrewNotes: o})
		}
		b, _, err := fitCrewItem(&obj, item)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := s.queueMoved(c, id, obj, moved, b); err != nil {
			return err
		}
	}
	if len(merge.notes) > 0 || len(merge.tidies) > 0 {
		if _, err := mergeCrewNotesLocked(s.Home, fleet, s.now, merge); err != nil {
			return fmt.Errorf("inbox: proposals not carried over: %w", err)
		}
	}
	return nil
}

// queueMoved writes the item with each moved scope's queue record, so a retry or a wait carries on.
func (s *Service) queueMoved(c crewChange, id string, obj CrewObject, moved []string, b []byte) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	from := readQueueEntry(s.Home, c.Fleet, c.Item)
	entry := readQueueEntry(s.Home, c.Fleet, id)
	queued := false
	for _, sc := range obj.Scopes {
		if !slices.Contains(moved, sc.ID) {
			continue
		}
		if q, ok := from.Scopes[sc.ID]; ok {
			entry.set(sc.ID, q)
		} else if sc.State == scopeWorking {
			entry.set(sc.ID, queuedScope{First: s.now(), Now: true})
		} else {
			continue
		}
		queued = true
	}
	if queued {
		if from.Last.After(entry.Last) {
			entry.Last = from.Last
		}
		if err := writeQueueEntry(s.Home, c.Fleet, id, entry); err != nil {
			return err
		}
	}
	return writeCrewItem(s.Home, id, b)
}
