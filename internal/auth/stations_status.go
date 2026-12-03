package auth

import "time"

// Summary is what this Mac tells the group about itself.
type Summary struct {
	Version string
	Ships   int
	Fleets  []FleetSummary
}

// FleetSummary names one configured fleet.
type FleetSummary struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// WithSummary gives this Mac's own summary.
func WithSummary(func() Summary) Option { return func(*Auth) {} }

// WithStatusDeadline bounds how long listing the stations waits for them.
func WithStatusDeadline(time.Duration) Option { return func(*Auth) {} }
