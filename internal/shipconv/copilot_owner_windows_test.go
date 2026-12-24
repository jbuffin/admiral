package shipconv

// The real Windows check with this test as the pane: the pane's creation time is what lets a ship be answered.

import (
	"context"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// startedHost is a host that also tells when a pane's process was created.
type startedHost struct {
	*boatHost
	started time.Time
}

func (h startedHost) ReadPaneStarted(context.Context, sessionhost.PaneID) (time.Time, error) {
	return h.started, nil
}

func TestWindowsAnswersAShipOnlyWithThePanesCreationTime(t *testing.T) {
	var made, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &made, &exited, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	for name, answerable := range map[string]bool{"the host gives the creation time": true, "the host gives none": false} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.svc.owns = nil
			h := f.boatHost()
			h.setPID(h.ship, os.Getpid())
			if answerable {
				f.svc.Ships.Host = startedHost{h, time.Unix(0, made.Nanoseconds())}
			}
			path := f.seedCopilot()
			srv := newFakeUIServer(t)
			f.uiServerShip("pilot", path, srv.port())
			s := openOn(t, f, srv, path, nil)

			s.peer.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
				"type": "elicitation.requested", "ephemeral": true, "id": "q1", "timestamp": "2026-01-02T03:04:05.000Z", "parentId": nil,
				"data": map[string]any{"requestId": "req-1", "toolCallId": "toolu_1", "message": "Which color?", "requestedSchema": map[string]any{"type": "object"}}}}})
			s.peer.barrier(s.sub, "read")

			if _, ok := f.svc.OpenHandle("pilot", "toolu_1"); ok != answerable {
				t.Errorf("an answer handle = %v, want %v", ok, answerable)
			}
		})
	}
}
