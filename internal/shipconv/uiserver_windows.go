package shipconv

import (
	"context"
	"net/netip"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// paneClock is a session host that knows when a pane's process was created. A process id is reused, so without
// it the pane can't be told apart and the answer is OwnerUnknown.
type paneClock interface {
	ReadPaneStarted(context.Context, sessionhost.PaneID) (time.Time, error)
}

func (s *Service) paneOwnsPort(pane string, port int, client netip.AddrPort) proctree.Owner {
	pid, ok := s.panePID(pane)
	if !ok {
		return proctree.OwnerUnknown
	}
	of := proctree.PaneProcess{PID: pid, Created: s.paneStarted(pane)}
	if !client.IsValid() {
		return proctree.ListenerOwner(port, of)
	}
	return proctree.ConnectionOwner(port, client, of)
}

// paneStarted is zero when the host can't say.
func (s *Service) paneStarted(pane string) time.Time {
	clock, ok := s.Ships.Host.(paneClock)
	if !ok {
		return time.Time{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	at, err := clock.ReadPaneStarted(ctx, sessionhost.PaneID(pane))
	if err != nil {
		return time.Time{}
	}
	return at
}
