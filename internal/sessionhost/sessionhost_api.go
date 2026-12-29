package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// PaneID is the host's opaque address of one pane, unique across the host. Only the host reads it.
// On tmux it is "%N@<socket path>", and two spellings of one socket path name the same pane.
type PaneID string

// PaneAt builds the id of the pane a hook runs in from $ADMIRAL_TMUX_SOCKET and $ADMIRAL_PANE
// (CurrentSocket and CurrentPane); an empty socket or a pane that is not "%N" is an error.
func PaneAt(socket, pane string) (PaneID, error) {
	if socket == "" || !ValidPaneID(pane) {
		return "", fmt.Errorf("sessionhost: no pane at socket %q, pane %q", socket, pane)
	}
	return encodePane(pane, socket), nil
}

// Option is one write of an @admiral- option; Name has no prefix.
type Option struct {
	Name    string
	Value   string
	IfUnset bool // keep an existing value
	Unset   bool // remove the option
}

// Target is where SetOptions writes, ReadOption reads and KillTarget ends: a session by name, or one pane.
type Target struct {
	Session string
	Pane    PaneID
	// Socket is the Session.Socket of a row: that server alone is asked for the name. "" looks across the host. It goes with no Pane, which names its own.
	Socket string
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
	// Access and LaunchArgs are recorded on the boat as its Role is.
	Access     string
	LaunchArgs []string
	Env        map[string]string
	// Unset names are removed from the pane's copy of the session's environment and Env; tmux refuses them.
	Unset   []string
	Command []string
	// PaneOptions are set before the harness starts, so no reader races it.
	PaneOptions [][2]string
}

// Size is a pane's window in character cells.
type Size struct{ Cols, Rows int }

// SizeMemo is what Grow saw before it resized: RestoreSize puts it back.
type SizeMemo struct {
	Before Size
	Own    string // the window's own window-size option, "" when unset
	Grown  bool
}

// Key is a key SendKey presses.
type Key string

const (
	KeyEnter  Key = "Enter"
	KeyEscape Key = "Escape"
	// KeyCtrlV is Ctrl-V, which Claude Code on macOS and Linux reads as "attach the image on the clipboard". On Windows that key is Alt+V.
	KeyCtrlV Key = "C-v"
)

var (
	ErrNoSession = errors.New("no such session")
	ErrPaneGone  = errors.New("no such pane")
	// ErrTextNotLoaded is a paste that failed before anything reached the pane.
	ErrTextNotLoaded = errors.New("the host could not take the text")
	// ErrHostUnavailable is the host not being reachable: the tmux binary is missing, or the host is not connected.
	ErrHostUnavailable = errors.New("the session host is unavailable")
	// ErrHostOutdated is a host too old for what the caller asked; tmux never returns it.
	ErrHostOutdated = errors.New("the session host is too old")
	// ErrNoHost is no pipe to connect to, the one failure that says no host is running.
	ErrNoHost = errors.New("no session host is running")
	// ErrHostClosing is a host that gave up its pipe and has not exited; it is not ErrNoHost, since its programs may still run.
	ErrHostClosing = errors.New("the session host is still closing")
	// ErrNotOurHost is a pipe under the host's name that another account owns or will not let this one open, or
	// that a less trusted process made.
	ErrNotOurHost = errors.New("the session host's pipe belongs to another account or a less trusted process")
	// ErrHostNotEmpty is a host that stayed because it holds a session or is at work on one.
	ErrHostNotEmpty = errors.New("the session host still has work")
	// ErrHostStayed is a host that was still there when the time it had to go ran out.
	ErrHostStayed = errors.New("the session host did not go in time")
	// ErrHostUnreached is a host that let no new connection in and was never reached before, so it cannot be ended.
	ErrHostUnreached = errors.New("cannot reach the session host to restart it")
	// ErrNoShutdown is a host from before the shutdown operation.
	ErrNoShutdown = errors.New("the session host cannot be told to shut down")
	// ErrAmbiguousSession is a name held in two places; nothing is read or written by that name.
	ErrAmbiguousSession = errors.New("more than one session has that name")
	// ErrSessionExists is StartSession's refusal of a name the host already holds.
	ErrSessionExists = errors.New("a session with that name exists")
)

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

// Ops is what any process may call. Failures name a missing session with ErrNoSession and a missing pane with ErrPaneGone.
// A session name is looked up across the whole host.
type Ops interface {
	// SetPaneBatches applies every batch in order in one unit, as SetOptions does for one target, and may fill a whole tmux message (MaxMessage).
	// All batches name panes of one server.
	SetPaneBatches(ctx context.Context, batches []PaneBatch) error
	// ReadOwnOption is the pane's own value, "" when unset, never the window's or the session's.
	ReadOwnOption(ctx context.Context, pane PaneID, name string) (string, error)
	// ReadOptions reads the names in one read, each as ReadOption would; every name has an entry.
	ReadOptions(ctx context.Context, target Target, names []string) (map[string]string, error)
	ReadPaneSession(ctx context.Context, pane PaneID) (PaneSession, error)
	// ReadLivePanes is every pane holding a status line or a transcript that is not a crew boat's. A server that cannot be read drops only its own panes; the error is for when none could be read.
	ReadLivePanes(ctx context.Context) ([]LivePane, error)
	// StartSession gives the pane the session's harness runs in. spec.Fleet picks where it starts; "" is the station.
	StartSession(ctx context.Context, spec SessionSpec) (PaneID, error)
	// StartPane adds a crew boat to a session, wherever that session runs.
	StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error)
	KillSession(ctx context.Context, name string) error
	// KillTarget is KillSession or KillPane of a Target, so a name can be ended on the one server named.
	KillTarget(ctx context.Context, target Target) error
	KillPane(ctx context.Context, pane PaneID) error
	// HasSession is false with a nil error for a missing session; an unavailable host is an error.
	HasSession(ctx context.Context, name string) (bool, error)
	// SetOptions applies the writes in the caller's order as one unit. It stops at the first failing write and keeps the earlier ones: there is no rollback. A batch too big for one invocation is a *LimitError and applies nothing.
	SetOptions(ctx context.Context, target Target, opts []Option) error
	// SetPaneOptionsIf is SetOptions on a pane, applied only while each held name still reads as given, "" for unset. Nothing lands between the comparison and the writes.
	SetPaneOptionsIf(ctx context.Context, pane PaneID, held map[string]string, opts []Option) (bool, error)
	// ReadOption is the option's value on the target, "" when unset; a session target reads it as the session's active pane sees it, so a pane's own value wins.
	ReadOption(ctx context.Context, target Target, name string) (string, error)
	// ReadSession fills Session.Socket.
	ReadSession(ctx context.Context, name string) (Session, error)
	// ReadSessions is every session of the host, for a process without a Snapshot. A part that cannot be read drops only its rows, and the error says so.
	ReadSessions(ctx context.Context) ([]Session, error)
	// EndHarness notes why, then ends the pane's process tree and keeps the pane; ErrPaneDead when it had already ended.
	EndHarness(ctx context.Context, session, reason string, grace time.Duration) error
	// EndHarnessOf is EndHarness of a session Target, so the harness is ended on the one server named.
	EndHarnessOf(ctx context.Context, target Target, reason string, grace time.Duration) error
	// Resize gives the pane's window that size and returns the size it took.
	Resize(ctx context.Context, pane PaneID, cols, rows int) (Size, error)
	// ResetSize gives the pane's window back to automatic sizing and returns the size it took.
	ResetSize(ctx context.Context, pane PaneID) (Size, error)
	// Grow gives the pane's window at least cols by rows, never smaller, and returns the size it took and what RestoreSize needs.
	Grow(ctx context.Context, pane PaneID, cols, rows int) (Size, SizeMemo, error)
	// RestoreSize puts back the window's size and its own window-size option from the memo of Grow, and returns the size it took.
	RestoreSize(ctx context.Context, pane PaneID, memo SizeMemo) (Size, error)
	// Paste pastes text as one bracketed paste and presses no key; keepLF keeps LF as LF.
	Paste(ctx context.Context, pane PaneID, text string, keepLF bool) error
	// ReadSessionOption is the session's own value, "" when unset, whatever a pane of it holds.
	ReadSessionOption(ctx context.Context, session, name string) (string, error)
	// ReadSessionEnv is the variable's value in a window the session opens now, "" when that window has none.
	ReadSessionEnv(ctx context.Context, session, name string) (string, error)
	// PasteMessage pastes text as one bracketed paste, then presses Enter.
	PasteMessage(ctx context.Context, pane PaneID, text string) error
	// SendBytes puts raw into the pane input byte for byte, as a terminal sends it.
	SendBytes(ctx context.Context, pane PaneID, raw []byte) error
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
	// Join opens a View on the pane. It is here, not on Ops, because one process must count a pane's Views.
	Join(ctx context.Context, pane PaneID) (View, error)
	// Snapshot is every session's rows, each with its Socket; lost is true for each Socket value that cannot be read now. A lost fleet server's rows are those last read from it; a lost station has none.
	// Pane ids in the rows are PaneID spellings.
	Snapshot() (sessions []Session, lost map[string]bool)
	// Subscribe merges every server's events, Gone included. The channel gets Lagged (with no Socket) before any event that follows a drop.
	Subscribe() (<-chan Event, func())
	// Ready closes once the station has been read and every server found at Run has finished its first attempt.
	Ready() <-chan struct{}
	// Known is true when nothing is lost or unread.
	Known() bool
	// StationKnown is Known for the station alone.
	StationKnown() bool
	// EnsureFleet brings the fleet's server up, before a launch that reads it first; ErrHostUnavailable before Run.
	EnsureFleet(ctx context.Context, fleet string) error
	// AwaitRead waits until the station and the fleet's server have been read; another server holds it only up to a bound. "" names no fleet.
	AwaitRead(ctx context.Context, fleet string) error
	// ReadFor is AwaitRead's question without the wait.
	ReadFor(fleet string) bool
	// ReadAll is whether a session missing from Snapshot means there is none.
	ReadAll() bool
	// TakeLate reports, once, that a session was already there when its server was first read past the bound.
	TakeLate(name string) bool
	// Sync returns once Snapshot shows every write made through this host before the call; ErrHostUnavailable before Run has connected, while the station is lost, or when any up server fails its read, so a caller that wrote to one session uses SyncSession.
	Sync(ctx context.Context) error
	// SyncSession is Sync for the server holding the session, so a hung server holds no other session's writes.
	SyncSession(ctx context.Context, name string) error
	// SyncSocket is Sync for one server.
	SyncSocket(ctx context.Context, socket string) error
	Unreadable() []string
	Run(ctx context.Context)
}

// Open gives the Ops of the host under home. fleets is read at each StartSession with a Fleet; nil refuses one.
func Open(home string, fleets func() []string) Ops { return newTmuxOps(home, fleets) }

// PipeOpener gives the Ops of the session host that serves pipe. It starts no host.
type PipeOpener func(pipe string) (Ops, error)

// OpenFromEnv gives a hook the Ops of the one server its pane runs on, and its own pane; it needs no home.
// ADMIRAL_SESSION_HOST names a session host's pipe, which open reaches, or the tmux and the server; a pane without it
// gets the tmux on PATH and CurrentSocket.
// Its calls by name see only that server, so they cannot report a name also held on another. It starts no session.
func OpenFromEnv(open PipeOpener) (Ops, PaneID, error) {
	if body, ok := strings.CutPrefix(os.Getenv(SessionHostEnv), pipeScheme); ok {
		return openPipe(body, open)
	}
	tmux, socket, err := envLocator()
	if err != nil {
		return nil, "", err
	}
	if socket == "" {
		socket = CurrentSocket()
	}
	pane, err := PaneAt(socket, CurrentPane())
	if err != nil {
		return nil, "", err
	}
	o := newTmuxOps("", nil)
	if tmux != "" {
		o.tmux, o.missing = tmux, false
	}
	o.only = socket
	return o, pane, nil
}

// InPipePane is true in a pane of a session host, whose commands reach it through OpenFromEnv.
func InPipePane() bool { return strings.HasPrefix(os.Getenv(SessionHostEnv), pipeScheme) }

func openPipe(body string, open PipeOpener) (Ops, PaneID, error) {
	name, err := parsePipeLocator(body)
	if err != nil {
		return nil, "", err
	}
	pane, err := PaneAt(pipeproto.Socket, CurrentPane())
	if err != nil {
		return nil, "", err
	}
	if open == nil {
		return nil, "", errors.New("sessionhost: this command cannot reach a session host")
	}
	ops, err := open(name)
	if err != nil {
		return nil, "", err
	}
	return ops, pane, nil
}

// OpenHomeFromEnv is Open(home, nil) for an in-pane command that also runs tmux itself, with the tmux both run, chosen as OpenFromEnv chooses it.
func OpenHomeFromEnv(home string) (Ops, string, error) {
	tmux, _, err := envLocator()
	if err != nil {
		return nil, "", err
	}
	if tmux == "" {
		if tmux, err = FindTmux(); err != nil {
			return nil, "", errors.New("tmux not found on PATH")
		}
	}
	return tmuxOps{tmux: tmux, home: home}, tmux, nil
}

// envLocator reads the pane's locator, both "" without one; tmux is also "" when its binary is gone.
func envLocator() (tmux, socket string, err error) {
	locator := os.Getenv(SessionHostEnv)
	if locator == "" {
		return "", "", nil
	}
	if tmux, socket, err = parseLocator(locator); err != nil {
		return "", "", err
	}
	// An upgrade can remove the binary a long-lived pane was started with; the PATH one then still reaches the server.
	if noBinary(tmux) {
		tmux = ""
	}
	return tmux, socket, nil
}

// Start gives the server's SessionHost, not yet connected: Run connects it. fleets is read live.
func Start(home string, fleets func() []string) SessionHost { return newTmuxHost(home, fleets) }

// TmuxServers is the tmux view and station Host inside a SessionHost made by Start, for the callers that have not moved yet; ok is false for another implementation.
func TmuxServers(h SessionHost) (view Servers, station *Host, ok bool) {
	t, ok := h.(*tmuxHost)
	if !ok {
		return nil, nil, false
	}
	return t.view, t.host, true
}

// StartAt is Start for a caller that holds the tmux path and the station socket, home/tmux.sock; it also gives the *Host under it: Run it once. With no fleet list it starts nothing on a fleet. Transitional: it goes with the last such caller.
func StartAt(tmux, sock string, fleets ...func() []string) (SessionHost, *Host) {
	ops := tmuxOps{tmux: tmux, missing: noBinary(tmux), home: filepath.Dir(sock)}
	if len(fleets) > 0 {
		ops.fleets = fleets[0]
	}
	h := hostOver(ops)
	return h, h.host
}

// OpenAt is the Ops of one server, whose pane ids are tmux's own, for a caller that holds the tmux path and socket itself. Transitional, like StartAt.
func OpenAt(tmux, sock string) Ops {
	return serverOps{srv: NewServer(tmux, sock), missing: noBinary(tmux)}
}

func (o serverOps) ReadSessions(ctx context.Context) ([]Session, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	if o.srv.refuse != nil {
		return nil, o.srv.refuse
	}
	bounded, cancel := context.WithTimeout(ctx, DefaultReadBound)
	defer cancel()
	rows, err := readOnce(bounded, o.srv.tmux, o.srv.socket)
	for i := range rows {
		rows[i].Socket = o.srv.socket
	}
	return rows, err
}

func noBinary(tmux string) bool {
	_, err := exec.LookPath(tmux)
	return err != nil
}

func socketIn(home string) string { return filepath.Join(home, "tmux.sock") }

// StateOptions are one state change's writes: ifUnset keeps permission:Bash whichever order Claude's two hooks come in, and a stop id is minted on needs_you only when none stands.
func StateOptions(reason string, ifUnset bool, state string) []Option {
	reasonOpt := Option{Name: "reason", Value: reason, IfUnset: ifUnset && reason != "", Unset: reason == ""}
	opts := []Option{reasonOpt}
	switch state {
	case "needs_you":
		opts = append(opts, Option{Name: OptStopID, Value: NewStopID(), IfUnset: ifUnset})
	case "working":
		opts = append(opts, Option{Name: OptStopID, Unset: true}, Option{Name: OptUnsent, Unset: true})
	}
	return append(opts, Option{Name: "state", Value: state})
}

// StopAnsweredOptions marks which route answered the stop; value is "<id>" or "<id> <via>", and empty clears the mark.
func StopAnsweredOptions(value string) []Option {
	return []Option{{Name: OptStopAnswered, Value: value, Unset: value == ""}}
}

// ActivityOptions stamps the pane's activity as a hook does, in UTC, so a key counts as the boat's first sign of life.
func ActivityOptions(at time.Time) []Option {
	return []Option{{Name: strings.TrimPrefix(ActivityOption, Prefix), Value: at.UTC().Format(time.RFC3339)}}
}

// UnsetOptions removes each option quietly: one never set is no error.
func UnsetOptions(names ...string) []Option {
	opts := make([]Option, len(names))
	for i, n := range names {
		opts[i] = Option{Name: n, Unset: true}
	}
	return opts
}

// MapOptions is the writes that make options match the map, in name order; an empty value unsets the option.
func MapOptions(values map[string]string) []Option {
	opts := make([]Option, 0, len(values))
	for _, n := range slices.Sorted(maps.Keys(values)) {
		opts = append(opts, Option{Name: n, Value: values[n], Unset: values[n] == ""})
	}
	return opts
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
