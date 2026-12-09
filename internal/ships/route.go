package ships

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// view is the one list of ships over the station and every Fleet tmux server. A Service built with a Host alone reads that Host.
func (s *Service) view() sessionhost.Servers {
	if s.Servers != nil {
		return s.Servers
	}
	return sessionhost.StationOnly(s.Host)
}

// stationKnown gates paths that need the station's list and no other: one lost fleet must not hold them.
func (s *Service) stationKnown() bool { return s.view().MemberKnown(s.Host.Socket()) }

// hostOn is the Host of the tmux server on sock; a row that carries none is the station's. A socket that is no
// member's is refused: its pane ids would name other panes on the station.
func (s *Service) hostOn(sock string) (*sessionhost.Host, error) {
	if sock == "" {
		return s.Host, nil
	}
	if h, ok := s.view().Host(sock); ok {
		return h, nil
	}
	return nil, fmt.Errorf("no tmux server of Admiral's on %s", sock)
}

// markAnswered writes the stop's answered mark on the pane's own server.
func (s *Service) markAnswered(ctx context.Context, sock, pane, mark string) error {
	h, err := s.hostOn(sock)
	if err != nil {
		return err
	}
	return h.MarkStopAnswered(ctx, pane, mark)
}

// tmuxOn is a Server on sock; a pane id means something only on the server that made it.
func (s *Service) tmuxOn(sock string) sessionhost.Server {
	return s.serverOn(sock).WithoutUTF8().StderrErrors()
}

// serverOn is a plain Server on sock; a row that carries none is the station's.
func (s *Service) serverOn(sock string) sessionhost.Server {
	if sock == "" {
		sock = s.Launcher.Socket
	}
	return sessionhost.NewServer(s.Launcher.Tmux, sock)
}

// hostOfName is the Host of the one server holding the name; a name on two servers is refused, and a name on none is the station's.
func (s *Service) hostOfName(name string) (sessionhost.Session, *sessionhost.Host, error) {
	socks := s.view().SocketsOf(name)
	switch len(socks) {
	case 0:
		return sessionhost.Session{}, s.Host, nil
	case 1:
		h, err := s.hostOn(socks[0])
		for _, row := range s.view().Sessions() {
			if row.Name == name {
				return row, h, err
			}
		}
		return sessionhost.Session{}, h, err
	}
	slices.Sort(socks)
	return sessionhost.Session{}, nil, fmt.Errorf("ship %q is on more than one tmux server: %s", name, strings.Join(socks, ", "))
}

// findOne is find for a writer: it refuses a name on two servers, where find takes whichever row comes first.
func (s *Service) findOne(name string) (sessionhost.Session, bool, error) {
	row, _, err := s.hostOfName(name)
	if err != nil {
		return sessionhost.Session{}, false, err
	}
	return row, row.Name == name && row.IsShip(), nil
}

func (s *Service) setOptions(ctx context.Context, name string, opts map[string]string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.SetOptions(ctx, name, opts)
}

func (s *Service) unsetPaneOption(ctx context.Context, name, opt string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.UnsetPaneOption(ctx, name, opt)
}

func (s *Service) setWorking(ctx context.Context, name string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.SetWorking(ctx, name)
}

func (s *Service) setNeedsYou(ctx context.Context, name, reason string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.SetNeedsYou(ctx, name, reason)
}

func (s *Service) killSession(ctx context.Context, name string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.KillSession(ctx, name)
}

// syncShip reads the one server holding the name, so a hung fleet never holds a write to another.
func (s *Service) syncShip(ctx context.Context, name string) error {
	_, h, err := s.hostOfName(name)
	if err != nil {
		return err
	}
	return h.Sync(ctx)
}

func (s *Service) syncOn(ctx context.Context, sock string) error {
	h, err := s.hostOn(sock)
	if err != nil {
		return err
	}
	return h.Sync(ctx)
}

// sockOf is the socket of the server holding the ship, "" when none does.
func (s *Service) sockOf(name string) string {
	if sess, ok := s.find(name); ok {
		return sess.Socket
	}
	return ""
}
