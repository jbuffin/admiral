package main

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type deadlineOps struct {
	sessionhost.SessionHost
	deadline time.Time
	bounded  bool
}

func (o *deadlineOps) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, nil }

func (o *deadlineOps) SetOptions(ctx context.Context, _ sessionhost.Target, _ []sessionhost.Option) error {
	o.deadline, o.bounded = ctx.Deadline()
	return nil
}

func TestATitleWriteGivesUpOnAHostThatDoesNotAnswer(t *testing.T) {
	ops := &deadlineOps{}
	titler := newTitler(t.TempDir(), nil, &ships.Service{Host: ops}, nil, nil)
	start := time.Now()
	if err := titler.Set(context.Background(), "ship", map[string]string{"title": "x"}); err != nil {
		t.Fatal(err)
	}
	if !ops.bounded {
		t.Fatal("the title write has no deadline")
	}
	if limit := start.Add(titleWriteLimit + time.Minute); ops.deadline.After(limit) {
		t.Fatalf("deadline %v is far past %v", ops.deadline, titleWriteLimit)
	}
}
