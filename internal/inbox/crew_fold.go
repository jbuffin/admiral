package inbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// FoldLegacyCrewNotes moves the unanswered per-run crew notes items of each configured fleet, oldest first, onto the
// fleet's open item and removes them. An item that can't be moved stays as it is.
func FoldLegacyCrewNotes(home string, fleets func(key string) (FleetInfo, bool)) error {
	proposalMu.Lock()
	defer proposalMu.Unlock()
	dir, err := openShipDir(home, AdmiralSession)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	defer dir.Close()

	var legacy []Item
	for _, it := range scanShip(dir, AdmiralSession) {
		o, ok := it.CrewObject()
		if !ok || it.Kind != KindCrewNotes || o.Opened != "" {
			continue
		}
		if f, ok := fleets(o.Fleet); !ok || f.Key == "" {
			continue
		}
		legacy = append(legacy, it)
	}
	slices.SortFunc(legacy, func(a, b Item) int {
		if before(a, b) {
			return -1
		}
		return 1
	})

	var errs []error
	for _, it := range legacy {
		o, _ := it.CrewObject()
		fleet, _ := fleets(o.Fleet)
		// The id of a per-run item ends in the run's hash, which keeps that run's report from adding its notes again.
		run := strings.TrimPrefix(it.ID, "crew-notes-")
		notes := slices.Clone(o.Notes)
		for i := range notes {
			notes[i].Sources = []NoteSource{{Run: run, Ship: o.Ship, RunDate: o.RunDate}}
		}
		if len(notes) > 0 {
			if err := mergeCrewNotesLocked(home, fleet, run, time.Now, notes); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", it.ID, err))
				continue
			}
		}
		if err := dir.Remove(it.ID + ".json"); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
