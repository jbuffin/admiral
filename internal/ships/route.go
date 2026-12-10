package ships

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
// ids would name other panes on the station.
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

// rowServer is the tmux server a row was listed on, for the writes a name alone cannot place: the host refuses a name two
// servers hold, and a fleet's name while the station is lost.
//
// Transitional: it goes when SessionHost can name a session's server.
func (s *Service) rowServer(sock string, err error) (*sessionhost.Host, bool) {
	if !errors.Is(err, sessionhost.ErrAmbiguousSession) && !errors.Is(err, sessionhost.ErrHostUnavailable) {
		return nil, false
	}
	h, err := s.hostOn(sock)
	return h, err == nil
}

func (s *Service) setRowOptions(ctx context.Context, sock, name string, opts map[string]string) error {
	err := s.setSessionOptions(ctx, name, opts)
	if h, ok := s.rowServer(sock, err); ok {
		return h.SetOptions(ctx, name, opts)
	}
	return err
}

// SetShipOptions writes a session option for a caller outside this package that never tries again, so a refused name must not lose it.
func (s *Service) SetShipOptions(ctx context.Context, session string, opts map[string]string) error {
	row, _, err := s.findOne(session)
	if err != nil {
		return err
	}
	return s.setRowOptions(ctx, row.Socket, session, opts)
}

func (s *Service) killRow(ctx context.Context, sock, name string) error {
	err := s.Host.KillSession(ctx, name)
	if h, ok := s.rowServer(sock, err); ok {
		return h.KillSession(ctx, name)
	}
	return err
}
