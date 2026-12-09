package sessionhost

import (
	"context"
	"errors"
)

// The stub of the SessionHost interface, so the conformance suite compiles before the tmux side exists; the implementation replaces this file.

// PaneID is the host's opaque address of one pane (%N on tmux).
type PaneID string

// Option is one write of an @admiral- option; Name has no prefix.
type Option struct {
	Name    string
	Value   string
	IfUnset bool // keep an existing value
	Unset   bool // remove the option
}

// Target is where SetOptions writes: a session by name, or one pane.
type Target struct {
	Session string
	Pane    PaneID
}

func SessionTarget(name string) Target { return Target{Session: name} }

func PaneTarget(id PaneID) Target { return Target{Pane: id} }

// PaneSpec starts a crew boat's pane inside a session; the pane stays after exit.
type PaneSpec struct {
	Name    string
	Harness string
	Dir     string
	Role    string
	Env     map[string]string
	Command []string
}

// Lagged follows the drop of an event to a full subscriber, before any later event.
const Lagged EventKind = Reset + 1

var (
	ErrNoSession       = errors.New("no such session")
	ErrPaneGone        = errors.New("no such pane")
	ErrHostUnavailable = errors.New("the session host is unavailable")
	ErrHostOutdated    = errors.New("the session host is too old")
)

var errNotImplemented = errors.New("sessionhost: not implemented")

// Ops is what any process may call.
type Ops interface {
	StartSession(ctx context.Context, spec SessionSpec) (PaneID, error)
	StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error)
	KillSession(ctx context.Context, name string) error
	KillPane(ctx context.Context, pane PaneID) error
	SetOptions(ctx context.Context, target Target, opts []Option) error
	ReadSession(ctx context.Context, name string) (Session, error)
}

// SessionHost is Ops plus the watcher only the server runs.
type SessionHost interface {
	Ops
	Snapshot() (sessions []Session, lost bool)
	Subscribe() (<-chan Event, func())
	Ready() <-chan struct{}
	Known() bool
	Sync(ctx context.Context) error
	Unreadable() []string
	Run(ctx context.Context)
}

// Open gives the Ops of the host whose socket is home/tmux.sock.
func Open(home string) Ops { return stubHost{} }

// Start gives the server's SessionHost, not yet connected: Run connects it.
func Start(home string) SessionHost { return stubHost{} }

// StateOptions are the writes of one state change, in order: the reason before the state, the stop id minted on needs_you and cleared on working.
func StateOptions(reason string, ifUnset bool, state string) []Option { return nil }

var closedReady = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

type stubHost struct{}

func (stubHost) StartSession(context.Context, SessionSpec) (PaneID, error) {
	return "", errNotImplemented
}
func (stubHost) StartPane(context.Context, string, PaneSpec) (PaneID, error) {
	return "", errNotImplemented
}
func (stubHost) KillSession(context.Context, string) error          { return errNotImplemented }
func (stubHost) KillPane(context.Context, PaneID) error             { return errNotImplemented }
func (stubHost) SetOptions(context.Context, Target, []Option) error { return errNotImplemented }
func (stubHost) ReadSession(context.Context, string) (Session, error) {
	return Session{}, errNotImplemented
}
func (stubHost) Snapshot() ([]Session, bool)       { return nil, true }
func (stubHost) Subscribe() (<-chan Event, func()) { return make(chan Event), func() {} }
func (stubHost) Ready() <-chan struct{}            { return closedReady }
func (stubHost) Known() bool                       { return false }
func (stubHost) Sync(context.Context) error        { return errNotImplemented }
func (stubHost) Unreadable() []string              { return nil }
func (stubHost) Run(ctx context.Context)           { <-ctx.Done() }
