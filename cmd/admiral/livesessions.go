package main

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// liveSessions lists every session the host holds for the launcher's naming, after a Sync so a ship launched a moment ago is in it; sessions whose options could not be read are alive and count with no name.
func liveSessions(h sessionhost.SessionHost) func() ([]sessionhost.Session, error) {
	return func() ([]sessionhost.Session, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Sync(ctx); err != nil {
			return nil, err
		}
		sessions, lost := h.Snapshot()
		if lost {
			return nil, sessionhost.ErrHostUnavailable
		}
		for _, name := range h.Unreadable() {
			sessions = append(sessions, sessionhost.Session{Name: name})
		}
		return sessions, nil
	}
}
