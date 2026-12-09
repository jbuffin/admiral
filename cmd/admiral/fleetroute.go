package main

import (
	"context"
	"errors"
	"time"

	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// serverReads is the part of the host's view the wiring reads.
type serverReads interface {
	Snapshot() ([]sessionhost.Session, map[string]bool)
	Unreadable() []string
}

// hostState is what the ship cards need to know of the servers: whether any is lost, and every unreadable name.
func hostState(view serverReads) (lost bool, unreadable []string) {
	_, lostBy := view.Snapshot()
	return len(lostBy) > 0, view.Unreadable()
}

// harnessEnder ends a ship's harness by the ship's name.
type harnessEnder interface {
	EndHarness(ctx context.Context, session, reason string, grace time.Duration) error
}

// wallClockEnderVia ends a ship's harness on the server that holds it; its pane stays, so the ship shows anchored.
func wallClockEnderVia(h harnessEnder) func(session string, minutes int) error {
	return func(session string, minutes int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := h.EndHarness(ctx, session, routines.WallClockReason(minutes), 5*time.Second)
		if errors.Is(err, sessionhost.ErrPaneDead) {
			return routines.ErrAlreadyEnded
		}
		return err
	}
}
