package launcher

import (
	"context"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// tmuxReads is what the tests read the launcher's sessions with.
type tmuxReads struct {
	tmux, sock string
	ops        sessionhost.Ops
}

func (l *Launcher) server() tmuxReads {
	return tmuxReads{tmux: l.Tmux, sock: l.Socket, ops: sessionhost.OpenAt(l.Tmux, l.Socket)}
}

func (r tmuxReads) SessionRows() ([][2]string, error) {
	return sessionhost.SessionRowsAt(r.tmux, r.sock)
}

func (r tmuxReads) ReadPaneOption(ctx context.Context, pane, name string) (string, error) {
	return r.ops.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), name)
}

func (r tmuxReads) ReadPaneStartCommand(ctx context.Context, pane string) (string, error) {
	return r.ops.ReadPaneStartCommand(ctx, sessionhost.PaneID(pane))
}

func (r tmuxReads) ShipOption(session, name string) (string, error) {
	return r.ops.ReadSessionOption(context.Background(), session, name)
}

// CrewNames gives "" for a pane with no crew boat.
func (r tmuxReads) CrewNames(session string) ([]string, error) {
	ship, err := r.ops.ReadSession(context.Background(), session)
	if err != nil {
		return nil, err
	}
	read, err := r.ops.ReadPaneSession(context.Background(), sessionhost.PaneID(ship.PaneID))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range read.Panes {
		names = append(names, p.CrewName)
	}
	return names, nil
}
