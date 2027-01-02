package crewapi

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
)

// FailSidecarWrites makes every sidecar write fail until the test ends.
func FailSidecarWrites(t *testing.T) {
	t.Helper()
	was := writeSidecar
	writeSidecar = func(string, string, Sidecar) error { return errors.New("the disk is full") }
	t.Cleanup(func() { writeSidecar = was })
}

// FailRemovingMission makes removing any mission file called file fail until the test ends.
func FailRemovingMission(t *testing.T, file string) {
	t.Helper()
	was := removeMission
	removeMission = func(path string) error {
		if filepath.Base(path) == file {
			return errors.New("the file is busy")
		}
		return was(path)
	}
	t.Cleanup(func() { removeMission = was })
}

// AfterListingMissions runs change after each reading of the mission folders, before the list reads a file again.
func AfterListingMissions(t *testing.T, change func()) {
	t.Helper()
	was := listMissions
	listMissions = func(in crew.MissionInput) crew.MissionResult {
		res := was(in)
		change()
		return res
	}
	t.Cleanup(func() { listMissions = was })
}

// HoldWrites takes the writers' lock, so a request that reaches its write waits there until release.
func HoldWrites(t *testing.T) (release func()) {
	t.Helper()
	writeMu.Lock()
	var done bool
	release = func() {
		if !done {
			done = true
			writeMu.Unlock()
		}
	}
	t.Cleanup(release)
	return release
}

// StoreKeepsASetStateOverAnOlderCheck reports each member's state after a check that began before a set of "a" finished with both members available.
func StoreKeepsASetStateOverAnOlderCheck() map[string]string {
	var u updateStore
	began := u.begin()
	u.set("work", "a", updateNone)
	return u.put("work", time.Time{}, map[string]string{"a": updateAvailable, "b": updateAvailable}, began)
}

// StoreTakesALaterCheckOverAnEarlierSet is the same, with the check beginning after the set.
func StoreTakesALaterCheckOverAnEarlierSet() map[string]string {
	var u updateStore
	u.set("work", "a", updateNone)
	began := u.begin()
	return u.put("work", time.Time{}, map[string]string{"a": updateAvailable, "b": updateAvailable}, began)
}

// AfterNoteSwapWrite runs after each scope a swap writes, so a test can kill the process there.
var AfterNoteSwapWrite = &afterNoteSwapWrite

// ApplyNotes drives the note writes KeepAdHoc makes, without an ad hoc member.
func ApplyNotes(home, key string, writes []NoteWrite) error {
	crewDir, _, err := walk(home, false, "fleets", key, "crew")
	if err != nil {
		return err
	}
	plans, err := planNotes(crewDir, writes)
	if err != nil {
		return err
	}
	return commitPlans(plans)
}
