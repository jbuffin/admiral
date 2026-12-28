package inbox

import (
	"errors"
	"fmt"
	"os"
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
		var notes []CrewNote
		// The item is a file on disk, so each row passes the checks its run's report did.
		for _, n := range o.Notes {
			note, fault := checkedNote(reportNote{Member: n.Member, Role: n.Role, Scope: n.Scope, Repo: &n.Repo, Note: n.Note, Replaces: n.Replaces}, o.RunDate, o.Ship)
			if fault != "" {
				fmt.Fprintf(os.Stderr, "admiral: inbox: %s: crew proposal skipped: %s\n", it.ID, fault)
				continue
			}
			if n.Scope != "repo" {
				n.Repo = ""
			}
			n.Note, n.Sources = note, []NoteSource{{Run: run, Ship: o.Ship, RunDate: o.RunDate}}
			notes = append(notes, n)
		}
		if len(notes) > 0 {
			if _, err := mergeCrewNotesLocked(home, fleet, time.Now, crewMerge{run: run, notes: notes, folding: true}); err != nil {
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
