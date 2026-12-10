package ships

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// findOne is find for a writer: it refuses a name on two servers, where find takes whichever row comes first.
func (s *Service) findOne(name string) (sessionhost.Session, bool, error) {
	var row sessionhost.Session
	var socks []string
	for _, sess := range s.sessions() {
		if sess.Name != name {
			continue
		}
		if len(socks) == 0 {
			row = sess
		}
		if !slices.Contains(socks, sess.Socket) {
			socks = append(socks, sess.Socket)
		}
	}
	if len(socks) > 1 {
		slices.Sort(socks)
		return sessionhost.Session{}, false, fmt.Errorf("ship %q is on more than one tmux server: %s", name, strings.Join(socks, ", "))
	}
	return row, row.Name == name && row.IsShip(), nil
}

// syncShip reads the one server holding the name, so a hung fleet never holds a write to another; a name on two reads them all.
func (s *Service) syncShip(ctx context.Context, name string) error {
	err := s.Host.SyncSession(ctx, name)
	if errors.Is(err, sessionhost.ErrAmbiguousSession) {
		return s.Host.Sync(ctx)
	}
	return err
}

// hostOn is the *Host of the tmux server on sock; "" is the station's. A socket that is no server's is refused: its pane
// ids would name other panes on the station. Only its test calls it: ships reaches a server through Target.Socket.
func (s *Service) hostOn(sock string) (*sessionhost.Host, error) {
	if view, station, ok := sessionhost.TmuxServers(s.Host); ok {
		if sock == "" {
			return station, nil
		}
		if h, found := view.Host(sock); found {
			return h, nil
		}
	}
	return nil, fmt.Errorf("no tmux server of Admiral's on %s", sock)
}

// setRowOptions writes on the server the row was listed on: by name alone the host refuses one two servers hold, and a fleet's
// while the station is lost. An empty sock looks across the host.
func (s *Service) setRowOptions(ctx context.Context, sock, name string, opts map[string]string) error {
	if len(opts) == 0 {
		return nil
	}
	return s.Host.SetOptions(ctx, sessionhost.Target{Session: name, Socket: sock}, sessionhost.MapOptions(opts))
}

// EndHarness ends a ship's harness on the server the list shows it on, so a lost station does not refuse it.
func (s *Service) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	row, _, err := s.findOne(session)
	if err != nil {
		return err
	}
	return s.Host.EndHarnessOf(ctx, sessionhost.Target{Session: session, Socket: row.Socket}, reason, grace)
}

// SetShipOptions writes a session option for a caller outside this package.
func (s *Service) SetShipOptions(ctx context.Context, session string, opts map[string]string) error {
	return s.setSessionOptions(ctx, session, opts)
}
