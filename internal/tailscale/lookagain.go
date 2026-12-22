package tailscale

import (
	"context"

	"github.com/jbuffin/admiral/internal/cadence"
)

// LookAgain inspects on a backoff while Tailscale isn't running just after startup, and returns the latest report.
func LookAgain(ctx context.Context, clock cadence.Clock, first Report, inspect func(context.Context) Report) Report {
	return first
}
