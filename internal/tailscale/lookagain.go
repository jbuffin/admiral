package tailscale

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/cadence"
)

// lookAgainWaits back off and end about two minutes after startup.
var lookAgainWaits = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}

// LookAgain inspects on a backoff while Tailscale isn't running just after startup, and returns the latest report.
func LookAgain(ctx context.Context, clock cadence.Clock, first Report, inspect func(context.Context) Report) Report {
	rep := first
	for _, wait := range lookAgainWaits {
		if c, ok := rep.Check(CheckRunning); ok && c.OK {
			break
		}
		select {
		case <-ctx.Done():
			return rep
		case <-clock.After(wait):
		}
		rep = inspect(ctx)
	}
	return rep
}
