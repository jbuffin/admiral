package sessionhost

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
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

func (s Server) limit() time.Duration { return cmp.Or(s.answerWithin, answerWithin) }

// boundCall gives the context a tmux client runs under: the caller's own deadline when it has one, else the Server's.
func (s Server) boundCall(parent context.Context) (context.Context, context.CancelFunc) {
	if _, ok := parent.Deadline(); ok {
		return parent, func() {}
	}
	if s.bound != nil {
		return s.bound(parent)
	}
	return context.WithTimeout(parent, s.limit())
}

// callErr says why a client failed: the caller's own cancellation or deadline, the Server's limit, or tmux's error.
func (s Server) callErr(parent, bounded context.Context, err error) error {
	switch {
	case parent.Err() != nil:
		return fmt.Errorf("%w (%w)", context.Cause(parent), err)
	case bounded.Err() != nil:
		return fmt.Errorf("%w within %s on %s (%w)", ErrNoAnswer, s.limit(), s.socket, err)
	}
	return err
}

// commandName names a batch by the command that spawns a pane, since that is what a stuck server was last asked.
func commandName(args []string) string {
	n := 1
	for i, a := range args {
		if a == ";" {
			n++
			continue
		}
		if i == 0 || args[i-1] == ";" {
			switch a {
			case "respawn-pane", "new-session", "new-window":
				return a
			}
		}
	}
	if n == 1 {
		return args[0]
	}
	return args[0] + " (" + strconv.Itoa(n) + " commands)"
}
