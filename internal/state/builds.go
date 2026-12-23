package state

import (
	"slices"
	"time"
)

// buildsKept is how long the record of a ship that is over, and holds PRs, is kept.
const buildsKept = 30 * 24 * time.Hour

// Build is what a fresh launch leaves for a later ship that resumes it, known by session and first launch.
type Build struct {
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
func buildKey(session string, launched time.Time) string {
	return session + " " + launched.UTC().Format(time.RFC3339)
}

func (b Build) clone() Build {
	b.Issues, b.PRs, b.Inherited = slices.Clone(b.Issues), slices.Clone(b.PRs), slices.Clone(b.Inherited)
	return b
}

// SetBuild writes the record of b's session and first launch.
func (s *Store) SetBuild(b Build) error {
	s.mu.Lock()
	if s.data.Builds == nil {
		s.data.Builds = map[string]Build{}
	}
	s.data.Builds[buildKey(b.Session, b.Launched)] = b.clone()
	s.mu.Unlock()
	return s.Flush()
}

// Build is the record of the ship first launched at launched.
func (s *Store) Build(session string, launched time.Time) (Build, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data.Builds[buildKey(session, launched)]
	return b.clone(), ok
}

// Builds is every record kept.
func (s *Store) Builds() []Build {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Build
	for _, b := range s.data.Builds {
		out = append(out, b.clone())
	}
	return out
}

// AddBuildPRs adds PRs to a ship's record, marked as inherited or not; a ship without a record is left without one.
func (s *Store) AddBuildPRs(session string, launched time.Time, urls []string, inherited bool, now time.Time) error {
	key := buildKey(session, launched)
	s.mu.Lock()
	b, ok := s.data.Builds[key]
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
	s.data.Builds[key] = b
	s.mu.Unlock()
	return s.Flush()
}

// PruneBuilds drops each record of a ship that is over once it holds no PRs or has not changed for 30 days.
func (s *Store) PruneBuilds(over func(Build) bool, now time.Time) error {
	changed := false
	for _, b := range s.Builds() { // over reads this store, so it runs unlocked
		ended := over(b)
		key := buildKey(b.Session, b.Launched)
		s.mu.Lock()
		cur, ok := s.data.Builds[key]
		switch {
		case !ok:
		case ended && (len(cur.PRs) == 0 || now.Sub(cur.Updated) > buildsKept):
			delete(s.data.Builds, key)
			changed = true
		// A ship still around is stamped daily, so the 30 days start when it is over.
		case !ended && now.Sub(cur.Updated) > 24*time.Hour:
			cur.Updated = now.UTC().Truncate(time.Second)
			s.data.Builds[key] = cur
			changed = true
		}
		s.mu.Unlock()
	}
	if !changed {
		return nil
	}
	return s.Flush()
}
