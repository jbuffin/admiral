package sessionhost

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// PaneID is the host's opaque address of one pane (%N on tmux).
type PaneID string

// Option is one write of an @admiral- option; Name has no prefix.
type Option struct {
	Name    string
	Value   string
	IfUnset bool // keep an existing value
	Unset   bool // remove the option
}

// Target is where SetOptions writes and ReadOption reads: a session by name, or one pane.
type Target struct {
	Session string
	Pane    PaneID
}

func SessionTarget(name string) Target { return Target{Session: name} }

func PaneTarget(id PaneID) Target { return Target{Pane: id} }

// PaneSpec starts a crew boat's pane inside a session; the pane stays after exit.
// Env["PATH"] is required and is the spawning client's PATH, not the pane's environment: it decides which binaries the boat's hooks find first.
type PaneSpec struct {
	Name    string
	Harness string
	Dir     string
	Role    string
	Env     map[string]string
	Command []string
}

// Size is a pane's window in character cells.
type Size struct{ Cols, Rows int }

// Key is a key SendKey presses.
type Key string

const (
	KeyEnter  Key = "Enter"
	KeyEscape Key = "Escape"
)

var (
	ErrNoSession = errors.New("no such session")
	ErrPaneGone  = errors.New("no such pane")
	// ErrHostUnavailable is the host not being reachable: the tmux binary is missing, or the host is not connected.
	ErrHostUnavailable = errors.New("the session host is unavailable")
	// ErrHostOutdated is a host too old for what the caller asked; tmux never returns it.
	ErrHostOutdated = errors.New("the session host is too old")
)

// Ops is what any process may call. Failures name a missing session with ErrNoSession and a missing pane with ErrPaneGone.
type Ops interface {
	// StartSession gives the pane the session's harness runs in.
	StartSession(ctx context.Context, spec SessionSpec) (PaneID, error)
	// StartPane adds a crew boat to a session.
	StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error)
	KillSession(ctx context.Context, name string) error
	KillPane(ctx context.Context, pane PaneID) error
	// HasSession is false with a nil error for a missing session; an unavailable host is an error.
	HasSession(ctx context.Context, name string) (bool, error)
	// SetOptions applies the writes in the caller's order as one unit. It stops at the first failing write and keeps the earlier ones: there is no rollback. A batch too big for one invocation is a *LimitError and applies nothing.
	SetOptions(ctx context.Context, target Target, opts []Option) error
	// ReadOption is the option's value on the target, "" when unset; a session target reads it as the session's active pane sees it, so a pane's own value wins.
	ReadOption(ctx context.Context, target Target, name string) (string, error)
	ReadSession(ctx context.Context, name string) (Session, error)
	// EndHarness notes why, then ends the pane's process tree and keeps the pane; ErrPaneDead when it had already ended.
	EndHarness(ctx context.Context, session, reason string, grace time.Duration) error
	// Resize gives the pane's window that size and returns the size it took.
	Resize(ctx context.Context, pane PaneID, cols, rows int) (Size, error)
	// ResetSize gives the pane's window back to automatic sizing and returns the size it took.
	ResetSize(ctx context.Context, pane PaneID) (Size, error)
	// PasteMessage pastes text as one bracketed paste, then presses Enter.
	PasteMessage(ctx context.Context, pane PaneID, text string) error
	// SendText types text as it is.
	SendText(ctx context.Context, pane PaneID, text string) error
	SendKey(ctx context.Context, pane PaneID, key Key) error
	Capture(ctx context.Context, pane PaneID) (string, error)
	ReadPaneStartCommand(ctx context.Context, pane PaneID) (string, error)
	ReadPanePID(ctx context.Context, pane PaneID) (int, error)
}

// SessionHost is Ops plus the watcher only the server runs.
type SessionHost interface {
	Ops
	Snapshot() (sessions []Session, lost bool)
	// Subscribe's channel gets Lagged before any event that follows a drop.
	Subscribe() (<-chan Event, func())
	Ready() <-chan struct{}
	Known() bool
	// Sync returns once Snapshot shows every write made through this host before the call; ErrHostUnavailable before Run has connected or after the connection is lost.
	Sync(ctx context.Context) error
	Unreadable() []string
	Run(ctx context.Context)
}

// Open gives the Ops of the host whose socket is home/tmux.sock.
func Open(home string) Ops { return newTmuxOps(home) }

// Start gives the server's SessionHost, not yet connected: Run connects it.
func Start(home string) SessionHost { return newTmuxHost(home) }

func socketIn(home string) string { return filepath.Join(home, "tmux.sock") }

// StateOptions are one state change's writes: ifUnset keeps permission:Bash whichever order Claude's two hooks come in, and a stop id is minted on needs_you only when none stands.
func StateOptions(reason string, ifUnset bool, state string) []Option {
	reasonOpt := Option{Name: "reason", Value: reason, IfUnset: ifUnset && reason != "", Unset: reason == ""}
	opts := []Option{reasonOpt}
	switch state {
	case "needs_you":
		opts = append(opts, Option{Name: OptStopID, Value: NewStopID(), IfUnset: ifUnset})
	case "working":
		opts = append(opts, Option{Name: OptStopID, Unset: true})
	}
	return append(opts, Option{Name: "state", Value: state})
}

// setOptionArgs adds -q to -o and -u so a value already set (or never set) does not stop the later writes of the list.
func setOptionArgs(cmd string, pane bool, target string, o Option) []string {
	args := []string{cmd}
	if pane {
		args = append(args, "-p")
	}
	switch {
	case o.Unset:
		args = append(args, "-u", "-q")
	case o.IfUnset:
		args = append(args, "-o", "-q")
	}
	args = append(args, "-t", target, Prefix+o.Name)
	if !o.Unset {
		args = append(args, o.Value)
	}
	return args
}
