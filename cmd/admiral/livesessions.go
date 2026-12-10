package main

import (
	"context"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// liveSessions lists every session the host holds for the launcher's naming, after a Sync so a ship launched a moment ago is in it; a session whose rows could not be read is alive and counts with the display name it holds itself.
func liveSessions(h sessionhost.SessionHost) func() ([]sessionhost.Session, error) {
	return func() ([]sessionhost.Session, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Sync(ctx); err != nil {
			return nil, err
		}
		// A lost fleet server's rows are held, so they still count; a lost station has none.
		sessions, _ := h.Snapshot()
		if !h.StationKnown() {
			return nil, sessionhost.ErrHostUnavailable
		}
		for _, name := range h.Unreadable() {
			s := sessionhost.Session{Name: name}
			// Its display name is taken too; one that ended or cannot be asked still counts by its session name.
			if shown, err := h.ReadSessionOption(ctx, name, "name"); err == nil {
				s.Options = map[string]string{"name": shown}
			}
			sessions = append(sessions, s)
		}
		return sessions, nil
	}
}
