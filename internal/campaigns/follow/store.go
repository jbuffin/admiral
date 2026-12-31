package follow

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/ships"
)

// Followed is one followed campaign as stored.
type Followed struct {
	ID         string
	URL        string // the parent's issue URL
	Fleet      string
	WorkRepo   string // a repository URL, or empty
	Overrides  map[string]campaigns.Override
	MaxShips   *int `json:"max_ships,omitempty"` // nil follows the station default
	FollowedAt time.Time
	EndedAt    time.Time // zero while the campaign is followed
	EndReason  string    // endUnfollowed or endEnded; empty on a record written before it was kept
	Tree       *github.TreeNode
	ReadAt     time.Time        // of the last good read
	TriedAt    time.Time        // of the last attempt, good or bad
	ReadError  string           // of the last failed read or change check, empty after a good one
	Baseline   *github.Baseline `json:",omitempty"` // what the last full read saw; nil asks for a full read
	CheckedAt  time.Time        // of the last change check that found the tree current
	CheckTried time.Time        // of the last change check, good or bad, or of a sweep that didn't reach it
	// StationPRs are the claim keys of children that had a pull request on a station since removed.
	StationPRs []string `json:",omitempty"`
}

func (f Followed) Ended() bool { return !f.EndedAt.IsZero() }

// Why a campaign stopped being followed.
const (
	endUnfollowed = "unfollowed" // the engineer stopped following it
	endEnded      = "ended"      // its tree closed
)

// endState says why an ended campaign ended; a record with no reason reads by its tree.
func (f Followed) endState() string {
	switch {
	case f.EndReason != "":
		return f.EndReason
	case allClosed(f.Tree):
		return endEnded
	}
	return endUnfollowed
}

// Store is the file of followed campaigns, campaigns.json under the home.
type Store struct {
	path string
	mu   sync.Mutex
	list []Followed
}

const storeFile = "campaigns.json"

var errUnknown = errors.New("no such campaign")

var errBadOrder = errors.New("bad campaign order")

// OpenStore reads the file under home; a missing file is an empty store.
func OpenStore(home string) (*Store, error) {
	s := &Store{path: filepath.Join(home, storeFile)}
	b, err := savefile.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var file struct{ Campaigns []Followed }
	if json.Unmarshal(b, &file) != nil {
		// as state.json: a file that can't be read is kept aside and Admiral starts with no campaigns
		if err := os.Rename(s.path, s.path+".bad"); err != nil {
			return nil, err
		}
		return s, nil
	}
	s.list = file.Campaigns
	return s, nil
}

// save writes the file whole, through a temp file in the same folder, so a crash leaves the old one. s.mu is held.
func (s *Store) save() error {
	b, err := json.MarshalIndent(map[string]any{"Campaigns": s.list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return savefile.Write(s.path, b, savefile.Options{Sync: true})
}

func clone(f Followed) Followed {
	if f.Overrides != nil {
		o := make(map[string]campaigns.Override, len(f.Overrides))
		for k, v := range f.Overrides {
			o[k] = v
		}
		f.Overrides = o
	}
	if f.MaxShips != nil {
		n := *f.MaxShips
		f.MaxShips = &n
	}
	return f
}

// keepPRs adds claim keys to the campaign's StationPRs.
func (s *Store) keepPRs(id string, keys []string) error {
	return s.update(id, func(f *Followed) {
		for _, k := range keys {
			if !slices.Contains(f.StationPRs, k) {
				// clipped, so the copy a failed save goes back to is left alone
				f.StationPRs = append(slices.Clip(f.StationPRs), k)
			}
		}
	})
}

func sameIssue(a, b string) bool {
	ka, oka := ships.ClaimKey(a)
	kb, okb := ships.ClaimKey(b)
	return oka && okb && ka == kb
}

// Lookup finds the campaign followed for the parent issue url, ended or not.
func (s *Store) Lookup(url string) (Followed, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.list {
		if sameIssue(f.URL, url) {
			return clone(f), true
		}
	}
	return Followed{}, false
}

// Follow adds f, or returns the campaign already followed for the same issue with created false.
func (s *Store) Follow(f Followed) (got Followed, created bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, have := range s.list {
		if sameIssue(have.URL, f.URL) {
			return clone(have), false, nil
		}
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Followed{}, false, err
	}
	f.ID = hex.EncodeToString(id[:])
	s.list = append(s.list, f)
	if err := s.save(); err != nil {
		s.list = s.list[:len(s.list)-1]
		return Followed{}, false, err
	}
	return clone(f), true, nil
}

func (s *Store) Get(id string) (Followed, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.list {
		if f.ID == id {
			return clone(f), true
		}
	}
	return Followed{}, false
}

// List returns every campaign, active and ended, in list order: as followed until Reorder changes it.
func (s *Store) List() []Followed {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Followed, len(s.list))
	for i, f := range s.list {
		out[i] = clone(f)
	}
	return out
}

// Reorder refills the list slots the ids hold with those campaigns in the sequence ids gives; the others keep theirs.
func (s *Store) Reorder(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) == 0 {
		return fmt.Errorf("%w: ids is empty", errBadOrder)
	}
	at := make(map[string]int, len(s.list))
	for i, f := range s.list {
		at[f.ID] = i
	}
	slots := make([]int, 0, len(ids))
	picked := make([]Followed, 0, len(ids))
	for _, id := range ids {
		i, ok := at[id]
		if !ok {
			return fmt.Errorf("%w: unknown or repeated campaign %q", errBadOrder, id)
		}
		delete(at, id)
		if len(slots) > 0 && s.list[i].Fleet != s.list[slots[0]].Fleet {
			return fmt.Errorf("%w: the campaigns are of more than one fleet", errBadOrder)
		}
		slots = append(slots, i)
		picked = append(picked, s.list[i])
	}
	before := slices.Clone(s.list)
	slices.Sort(slots)
	for n, f := range picked {
		s.list[slots[n]] = f
	}
	if err := s.save(); err != nil {
		s.list = before
		return err
	}
	return nil
}

// update changes one campaign and saves; the change is undone when the save fails.
func (s *Store) update(id string, change func(f *Followed)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		before := clone(s.list[i])
		change(&s.list[i])
		if err := s.save(); err != nil {
			s.list[i] = before
			return err
		}
		return nil
	}
	return errUnknown
}

// End ends a campaign whose tree closed.
func (s *Store) End(id string, at time.Time) error { return s.endFor(id, at, endEnded) }

// Unfollow ends a campaign the engineer stopped following.
func (s *Store) Unfollow(id string, at time.Time) error { return s.endFor(id, at, endUnfollowed) }

func (s *Store) endFor(id string, at time.Time, reason string) error {
	return s.update(id, func(f *Followed) {
		if f.EndedAt.IsZero() {
			f.EndedAt, f.EndReason = at, reason
		}
	})
}

// Resume follows an unfollowed campaign again on the tree just read; it reports false and changes nothing when the campaign is no longer in that state.
func (s *Store) Resume(id string, tree *github.TreeNode, base *github.Baseline, at time.Time) (bool, error) {
	applied := false
	err := s.update(id, func(f *Followed) {
		if !f.Ended() || f.endState() != endUnfollowed {
			return
		}
		applied = true
		f.EndedAt, f.EndReason = time.Time{}, ""
		f.Tree, f.Baseline, f.ReadAt, f.TriedAt, f.ReadError = tree, base, at, at, ""
	})
	return applied && err == nil, err
}

// SetOverride stores o for the child; a zero override removes it.
func (s *Store) SetOverride(id, childURL string, o campaigns.Override) error {
	return s.update(id, func(f *Followed) {
		if o.Mode == "" {
			delete(f.Overrides, childURL)
			return
		}
		if f.Overrides == nil {
			f.Overrides = map[string]campaigns.Override{}
		}
		f.Overrides[childURL] = o
	})
}

func (s *Store) SetWorkRepo(id, repo string) error {
	return s.update(id, func(f *Followed) { f.WorkRepo = repo })
}

// SetMaxShips sets the campaign's own maximum; nil goes back to the station default.
func (s *Store) SetMaxShips(id string, n *int) error {
	return s.update(id, func(f *Followed) { f.MaxShips = n })
}

// SetRead records a read; a nil tree keeps the last good one and notes the error.
func (s *Store) SetRead(id string, tree *github.TreeNode, base *github.Baseline, at time.Time, readErr string) error {
	return s.update(id, func(f *Followed) {
		if tree != nil {
			f.Tree, f.ReadAt = tree, at
		}
		f.Baseline = base
		f.TriedAt = at
		f.ReadError = readErr
	})
}

// SetChecked records a change check of seen, keeping the tree and baseline; current says it found nothing new.
// It does nothing when the campaign was read or ended since seen was taken.
func (s *Store) SetChecked(seen Followed, at time.Time, current bool, checkErr string) error {
	return s.update(seen.ID, func(f *Followed) {
		if f.Ended() || !f.ReadAt.Equal(seen.ReadAt) || !f.TriedAt.Equal(seen.TriedAt) {
			return
		}
		f.CheckTried, f.ReadError = at, checkErr
		if current {
			f.CheckedAt = at
		}
	})
}
