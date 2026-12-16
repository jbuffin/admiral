// Package cadence runs a background check for newer versions on a shared schedule.
package cadence

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
)

const (
	firstCheck    = time.Minute
	interval      = 12 * time.Hour
	afterTurnedOn = 10 * time.Second
)

// Clock is a check's source of time; tests drive it by hand.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Real is the machine's clock.
type Real struct{}

func (Real) Now() time.Time                         { return time.Now() }
func (Real) After(d time.Duration) <-chan time.Time { return time.After(d) }

type Schedule struct {
	Clock         Clock
	FirstCheckEnv string // shortens the first delay, for tests
	// Enabled is read at every tick; Changed (may be nil) says the answer may have changed.
	Enabled func() bool
	Changed <-chan struct{}
	Check   func(context.Context)
	// Forget drops the last result, so turning the check back on never serves a stale one.
	Forget func()
}

// Run blocks until ctx ends.
func (s Schedule) Run(ctx context.Context) {
	var timer <-chan time.Time
	on := s.Enabled()
	if on {
		timer = s.Clock.After(delay.From(s.FirstCheckEnv, firstCheck))
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer:
			if !s.Enabled() {
				on, timer = false, nil
				s.Forget()
				continue
			}
			s.Check(ctx)
			timer = s.Clock.After(interval)
		case <-s.Changed:
			now := s.Enabled()
			switch {
			case now && !on:
				timer = s.Clock.After(afterTurnedOn)
			case !now:
				timer = nil
				s.Forget()
			}
			on = now
		}
	}
}
