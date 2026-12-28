package inbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/savefile"
)

// crewQueueMu is held while an item is queued and written, so the job never takes the entry of an item not yet written for a leftover.
var crewQueueMu sync.Mutex

func queueDir(home, fleetKey string) string { return filepath.Join(home, "crew-check", fleetKey) }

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

// queueEntry is a crew notes item's file in the queue: the plans it waits for. An empty one makes each working scope
// due at once.
type queueEntry struct {
	Last   time.Time              `json:"last"` // when the fleet's newest note arrived
	Scopes map[string]queuedScope `json:"scopes,omitempty"`
}

type queuedScope struct {
	First time.Time `json:"first"` // when its oldest unplanned note arrived
	Now   bool      `json:"now,omitempty"`
	// Failed is why not even a failed plan fit on the item, and Base what was planned: it waits for a change or a retry.
	Failed string `json:"failed,omitempty"`
	Base   string `json:"base,omitempty"`
}

// A journey shortens the quiet wait, so it need not sit through it.
var planQuiet = delay.From("ADMIRAL_CREW_PLAN_QUIET", 15*time.Second)

const planLongest = 60 * time.Second

func (e *queueEntry) set(id string, q queuedScope) {
	if e.Scopes == nil {
		e.Scopes = map[string]queuedScope{}
	}
	e.Scopes[id] = q
}

func (e *queueEntry) arrive(scopes []string, at time.Time) {
	if at.After(e.Last) {
		e.Last = at
	}
	for _, id := range scopes {
		if q, ok := e.Scopes[id]; !ok || q.Failed != "" {
			e.set(id, queuedScope{First: at})
		}
	}
}

// due is when the scope is to be planned; the zero time is at once.
func (e queueEntry) due(id string) time.Time {
	q, ok := e.Scopes[id]
	if !ok || q.Now {
		return time.Time{}
	}
	quiet, latest := e.Last.Add(planQuiet), q.First.Add(planLongest)
	if latest.Before(quiet) {
		return latest
	}
	return quiet
}

func queuePath(home, fleetKey, itemID string) string {
	return filepath.Join(queueDir(home, fleetKey), itemID+".json")
}

func readQueueEntry(home, fleetKey, itemID string) queueEntry {
	var e queueEntry
	if b, err := os.ReadFile(queuePath(home, fleetKey, itemID)); err == nil && json.Unmarshal(b, &e) != nil {
		return queueEntry{}
	}
	return e
}

func writeQueueEntry(home, fleetKey, itemID string, e queueEntry) error {
	if err := os.MkdirAll(queueDir(home, fleetKey), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return savefile.Write(queuePath(home, fleetKey, itemID), b, savefile.Options{})
}

// dropLeftoverEntries removes the queue's entries with no open crew notes item behind them.
func dropLeftoverEntries(home string) {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	fleets, _ := os.ReadDir(filepath.Join(home, "crew-check"))
	for _, fleet := range fleets {
		entries, _ := os.ReadDir(queueDir(home, fleet.Name()))
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), ".json")
			if _, open := openCrewNotes(home, id); ok && !open {
				_ = os.Remove(filepath.Join(queueDir(home, fleet.Name()), e.Name()))
			}
		}
	}
}
