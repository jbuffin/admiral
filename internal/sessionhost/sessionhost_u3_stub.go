package sessionhost

import (
	"context"
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// PaneBatch is one pane's writes within SetPaneBatches.
type PaneBatch struct {
	Pane    PaneID
	Options []Option
	// CrewOnly skips the batch unless the pane is a crew boat's.
	CrewOnly bool
}

// PaneSession is a pane's session as seen from that pane.
type PaneSession struct {
	Session string
	Harness string // of the pane asked about
	Panes   []SessionPane
}

// SessionPane is one pane of a PaneSession, the asked one included.
type SessionPane struct {
	ID       PaneID
	Dead     bool
	CrewName string // "" for a pane that is no crew boat
	Launched string
	Activity string
	CrewHeld string
}

type u3Ops interface {
	// SetPaneBatches applies every batch in order in one unit, as SetOptions does for one target.
	SetPaneBatches(ctx context.Context, batches []PaneBatch) error
	// ReadOwnOption is the pane's own value, "" when unset, never the window's or the session's.
	ReadOwnOption(ctx context.Context, pane PaneID, name string) (string, error)
	// ReadOptions reads the names in one read, each as ReadOption would; every name has an entry.
	ReadOptions(ctx context.Context, target Target, names []string) (map[string]string, error)
	// ListSessions is every session, none when no server is running.
	ListSessions(ctx context.Context) ([]Session, error)
	ReadPaneSession(ctx context.Context, pane PaneID) (PaneSession, error)
	// ReadLivePanes is every pane holding a status line or a transcript that is not a crew boat's.
	ReadLivePanes(ctx context.Context) ([]LivePane, error)
}

func (o tmuxOps) SetPaneBatches(context.Context, []PaneBatch) error { return errNotImplemented }

func (o tmuxOps) ReadOwnOption(context.Context, PaneID, string) (string, error) {
	return "", errNotImplemented
}

func (o tmuxOps) ReadOptions(context.Context, Target, []string) (map[string]string, error) {
	return nil, errNotImplemented
}

func (o tmuxOps) ListSessions(context.Context) ([]Session, error) { return nil, errNotImplemented }

func (o tmuxOps) ReadPaneSession(context.Context, PaneID) (PaneSession, error) {
	return PaneSession{}, errNotImplemented
}

func (o tmuxOps) ReadLivePanes(context.Context) ([]LivePane, error) { return nil, errNotImplemented }

// OpenFromEnv is the host and pane of a program running inside a pane.
func OpenFromEnv() (Ops, PaneID, error) { return nil, "", errNotImplemented }
