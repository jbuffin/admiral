package sessionhost

import (
	"context"
	"fmt"
	"time"
)

// ErrNoAnswer is what a call fails with when the Server's own limit on a tmux client ran out. It is not a caller's
// cancellation or deadline.
var ErrNoAnswer = fmt.Errorf("tmux did not answer: %w", context.DeadlineExceeded)

// withAnswerWithin sets how long a call whose context has no deadline may take; zero keeps answerWithin.
func (s Server) withAnswerWithin(d time.Duration) Server { s.answerWithin = d; return s }

// withBound replaces how a call's bounded context is made from its parent, so a test ends a call on a signal.
func (s Server) withBound(f func(parent context.Context) (context.Context, context.CancelFunc)) Server {
	s.bound = f
	return s
}
