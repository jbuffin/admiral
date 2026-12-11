package main

import (
	"context"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// oneUnreadable is a host whose one session's rows could not be read, though its own options still can.
type oneUnreadable struct{ sessionhost.SessionHost }

func (oneUnreadable) Sync(context.Context) error                         { return nil }
func (oneUnreadable) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, nil }
func (oneUnreadable) StationKnown() bool                                 { return true }
func (oneUnreadable) Unreadable() []string                               { return []string{"dory"} }
func (oneUnreadable) ReadSessionOption(_ context.Context, session, name string) (string, error) {
	return map[string]string{"dory name": "Dory"}[session+" "+name], nil
}

func TestAnUnreadableSessionsDisplayNameIsListedForNaming(t *testing.T) {
	sessions, err := liveSessions(oneUnreadable{})()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Name != "dory" || sessions[0].Options["name"] != "Dory" {
		t.Errorf("sessions = %+v, want dory with the display name Dory", sessions)
	}
}
