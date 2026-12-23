package state

import (
	"slices"
	"time"
)

// recordsKept is how long the record of a ship that is over, and holds PRs, is kept.
const recordsKept = 30 * 24 * time.Hour

// BuildRecord is what a fresh launch leaves for a later ship that resumes it, known by session and first launch.
type BuildRecord struct {
	Session   string    `json:"session"`
	Launched  time.Time `json:"launched"`
	Fleet     string    `json:"fleet"`
	SkillKind string    `json:"skill_kind,omitempty"`
	Issues    []string  `json:"issues,omitempty"`
	Run       string    `json:"run,omitempty"`
	PRs       []string  `json:"prs,omitempty"`
	Inherited []string  `json:"inherited,omitempty"`
	Updated   time.Time `json:"updated"`
}

// A session's name is reused, so its first launch is part of the key.
func recordKey(session string, launched time.Time) string {
	return session + " " + launched.UTC().Format(time.RFC3339)
}

func (b BuildRecord) clone() BuildRecord {
	b.Issues, b.PRs, b.Inherited = slices.Clone(b.Issues), slices.Clone(b.PRs), slices.Clone(b.Inherited)
	return b
}

func (s *Store) SetBuildRecord(b BuildRecord) error {
	s.mu.Lock()
	if s.data.BuildRecords == nil {
		s.data.BuildRecords = map[string]BuildRecord{}
	}
	s.data.BuildRecords[recordKey(b.Session, b.Launched)] = b.clone()
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) BuildRecord(session string, launched time.Time) (BuildRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data.BuildRecords[recordKey(session, launched)]
	return b.clone(), ok
}

func (s *Store) BuildRecords() []BuildRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []BuildRecord
	for _, b := range s.data.BuildRecords {
		out = append(out, b.clone())
	}
	return out
}

// AddBuildPRs adds PRs to a ship's record, marked as inherited or not; a ship without a record is left without one.
func (s *Store) AddBuildPRs(session string, launched time.Time, urls []string, inherited bool, now time.Time) error {
	key := recordKey(session, launched)
	s.mu.Lock()
	b, ok := s.data.BuildRecords[key]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	b = b.clone()
	had := len(b.PRs) + len(b.Inherited)
	b.PRs = union(b.PRs, urls)
	if inherited {
		b.Inherited = union(b.Inherited, urls)
	}
	if len(b.PRs)+len(b.Inherited) == had {
		s.mu.Unlock()
		return nil
	}
	b.Updated = now.UTC().Truncate(time.Second)
	s.data.BuildRecords[key] = b
	s.mu.Unlock()
	return s.Flush()
}

// PruneBuildRecords drops each record of a ship that is over once it holds no PRs or has not changed for 30 days.
func (s *Store) PruneBuildRecords(over func(BuildRecord) bool, now time.Time) {
	for _, b := range s.BuildRecords() { // over reads this store, so it runs unlocked
		ended := over(b)
		key := recordKey(b.Session, b.Launched)
		s.mu.Lock()
		cur, ok := s.data.BuildRecords[key]
		switch {
		case !ok:
		case ended && (len(cur.PRs) == 0 || now.Sub(cur.Updated) > recordsKept):
			delete(s.data.BuildRecords, key)
			s.changed() // a delayed write, as the caller holds its own lock
		// A ship still around is stamped daily, so the 30 days start when it is over.
		case !ended && now.Sub(cur.Updated) > 24*time.Hour:
			cur.Updated = now.UTC().Truncate(time.Second)
			s.data.BuildRecords[key] = cur
			s.changed()
		}
		s.mu.Unlock()
	}
}
