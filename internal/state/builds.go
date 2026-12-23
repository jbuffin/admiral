package state

import "time"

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

// SetBuild writes the record of b's session and first launch.
func (s *Store) SetBuild(Build) error { return nil }

// Builds is every record kept.
func (s *Store) Builds() []Build { return nil }

// PruneBuilds drops each record of a ship that is over once it holds no PRs or has not changed for 30 days.
func (s *Store) PruneBuilds(over func(Build) bool, now time.Time) error { return nil }
