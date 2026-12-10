package launcher

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// boundedOps records the deadline a session start was given.
type boundedOps struct {
	sessionhost.Ops
	deadline *time.Time
}

func (o boundedOps) StartSession(ctx context.Context, _ sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	*o.deadline, _ = ctx.Deadline()
	return "", nil
}

func TestASessionStartIsBoundedByEnsureTimeout(t *testing.T) {
	t.Parallel()
	var deadline time.Time
	l := &Launcher{Ops: boundedOps{deadline: &deadline}, EnsureTimeout: time.Hour}

	if err := l.createSession("", "", "alpha", "/src", nil, nil, nil, nil, []string{"cat"}, true); err != nil {
		t.Fatalf("createSession: %v", err)
	}

	if left := time.Until(deadline); deadline.IsZero() || left > time.Hour {
		t.Errorf("deadline = %v, want one within EnsureTimeout", deadline)
	}
}
