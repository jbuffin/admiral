package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/savefile"
)

// crewState is what a fleet's proposals keep outside its items: the last id given, and the proposals and tidies no item
// has room for yet.
type crewState struct {
	LastID   int         `json:"last_id"`
	Overflow []CrewNote  `json:"overflow,omitempty"`
	Tidies   []NoteScope `json:"tidies,omitempty"`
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

// loadCrewState is readCrewState for a writer: a file that is not JSON is set aside, never deleted, so one broken file
// does not stop every later run of the fleet.
func loadCrewState(home, fleetKey string) (crewState, error) {
	st, err := readCrewState(home, fleetKey)
	var syntax *json.SyntaxError
	var mistyped *json.UnmarshalTypeError
	if !errors.As(err, &syntax) && !errors.As(err, &mistyped) {
		return st, err
	}
	path := crewStatePath(home, fleetKey)
	aside := path + ".broken"
	for n := 2; ; n++ {
		if _, err := os.Lstat(aside); errors.Is(err, fs.ErrNotExist) {
			break
		}
		aside = path + ".broken-" + strconv.Itoa(n)
	}
	if rerr := savefile.Rename(path, aside, nil); rerr != nil {
		return crewState{}, rerr
	}
	fmt.Fprintf(os.Stderr, "admiral: fleet %s: %s could not be read (%v), so it is now %s\n", fleetKey, path, err, aside)
	return crewState{LastID: lastNoteID(home, fleetKey)}, nil
}

// lastNoteID is the highest id any crew notes item of the fleet holds.
func lastNoteID(home, fleetKey string) (last int) {
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return 0
	}
	defer dir.Close()
	for _, it := range scanShip(dir, AdmiralSession) {
		if o, ok := it.CrewObject(); ok && it.Kind == KindCrewNotes && o.Fleet == fleetKey {
			for _, n := range slices.Concat(o.Notes, o.Dismissed) {
				last = max(last, idNumber(n.ID))
			}
		}
	}
	return last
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

// startDrain opens an item for the proposals of each fleet that has none, such as after a crash. An open item gets no
// more: nothing has made room on it.
func (s *Service) startDrain() {
	s.drainOverflow("", false)
}

// drainOverflow puts what waits in the fleet's crew state, or every fleet's when only is empty, on its open item,
// opening one if it was answered. pull says room was made on an open item. A failure is tried again by the crew loop.
func (s *Service) drainOverflow(only string, pull bool) {
	files, _ := os.ReadDir(filepath.Join(s.Home, "crew-overflow"))
	for _, f := range files {
		key, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || only != "" && key != only {
			continue
		}
		_, err := mergeCrewNotes(s.Home, s.fleetInfo(key), s.now, crewMerge{pull: pull})
		s.drained(key, pull, err)
	}
}

// drainRetry is when to try a failed drain again, and whether room had been made for it.
type drainRetry struct {
	at   time.Time
	pull bool
}

func (s *Service) drained(key string, pull bool, err error) {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if err == nil {
		delete(s.drainFailed, key)
		return
	}
	fmt.Fprintf(os.Stderr, "admiral: fleet %s: crew notes still waiting for room: %v\n", key, err)
	if s.drainFailed == nil {
		s.drainFailed = map[string]drainRetry{}
	}
	s.drainFailed[key] = drainRetry{at: s.now().Add(planAgain), pull: pull || s.drainFailed[key].pull}
}

// retryDrains drains again each fleet whose failed drain is due, and no other.
func (s *Service) retryDrains() {
	s.drainMu.Lock()
	due := map[string]bool{}
	for key, r := range s.drainFailed {
		if !r.at.After(s.now()) {
			due[key] = r.pull
		}
	}
	s.drainMu.Unlock()
	for key, pull := range due {
		s.drainOverflow(key, pull)
	}
}

func (s *Service) nextDrain() (at time.Time, ok bool) {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	at, ok = s.settleAt, !s.settleAt.IsZero()
	for _, r := range s.drainFailed {
		if !ok || r.at.Before(at) {
			at, ok = r.at, true
		}
	}
	return at, ok
}

// servedWaiting tells the page how many proposals of an open item's fleet are not on it.
func (s *Service) servedWaiting(it Item) Item {
	o, ok := it.CrewObject()
	if !ok || it.Kind != KindCrewNotes {
		return it
	}
	state, err := readCrewState(s.Home, o.Fleet)
	if err != nil || len(state.Overflow) == 0 {
		return it
	}
	if _, err := os.Lstat(filepath.Join(s.Home, "inbox", AdmiralSession, answerName(it.ID))); err == nil {
		return it
	}
	o.MoreWaiting = len(state.Overflow)
	object, err := json.Marshal(o)
	if err != nil {
		return it
	}
	it.fields = maps.Clone(it.fields)
	it.fields[KindCrewNotes] = object
	return it
}

// dedupeNotes keeps one row of each proposal, with the runs of every copy.
func dedupeNotes(notes []CrewNote) []CrewNote {
	var out []CrewNote
	at := map[noteKey]int{}
	for _, n := range notes {
		if i, ok := at[keyOf(n)]; ok {
			out[i].Sources = withRuns(slices.Clone(out[i].Sources), n.Sources)
			continue
		}
		at[keyOf(n)] = len(out)
		out = append(out, n)
	}
	return out
}

func dedupeScopes(scopes []NoteScope) []NoteScope {
	var out []NoteScope
	for _, s := range scopes {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// canonicalRepos gives each repo note and tidy one spelling of its repo, the saved file's before one already waiting, so two
// spellings are never two scopes over one file on a disk that ignores case.
func canonicalRepos(home, fleetKey string, o CrewObject, state crewState, notes []CrewNote, tidies []NoteScope) {
	seen := slices.Concat(o.Notes, o.Dismissed, state.Overflow)
	for _, sc := range o.Scopes {
		seen = append(seen, CrewNote{Member: sc.Member, Scope: sc.Scope, Repo: sc.Repo})
	}
	spell := func(member, repo string) string {
		if slug, ok := savedSpelling(home, fleetKey, member, repo); ok {
			return slug
		}
		if at := slices.IndexFunc(seen, func(have CrewNote) bool {
			return have.Member == member && have.Scope == "repo" && strings.EqualFold(have.Repo, repo)
		}); at >= 0 {
			return seen[at].Repo
		}
		return repo
	}
	for i := range notes {
		if n := &notes[i]; n.Scope == "repo" {
			n.Repo = spell(n.Member, n.Repo)
			seen = append(seen, *n)
		}
	}
	for i := range tidies {
		if t := &tidies[i]; t.Scope == "repo" {
			t.Repo = spell(t.Member, t.Repo)
			seen = append(seen, CrewNote{Member: t.Member, Scope: t.Scope, Repo: t.Repo})
		}
	}
}

// savedSpelling is how the member's saved notes spell the repo, the exact spelling before any other.
func savedSpelling(home, fleetKey, member, slug string) (string, bool) {
	var ignored []crew.Diagnostic
	_, repos := crew.MemberNotes(filepath.Join(home, "fleets", fleetKey, "crew", "memory"), member, &ignored)
	if _, ok := repos[slug]; ok {
		return slug, true
	}
	for _, have := range slices.Sorted(maps.Keys(repos)) {
		if strings.EqualFold(have, slug) {
			return have, true
		}
	}
	return "", false
}
