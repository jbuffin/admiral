package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// syncReads bounds the re-reads Sync does while a cut row leaves a session unread.
const syncReads = 5

// tmuxHost is SessionHost over the Set of tmux servers and the one-shot Ops.
type tmuxHost struct {
	tmuxOps
	host    *Host // the station's
	set     *Set  // nil without a tmux binary
	view    Servers
	focus   *focusDesk
	joins   *joins
	started atomic.Bool // Run was called
}

func newTmuxHost(home string, fleets func() []string) *tmuxHost {
	return hostOver(newTmuxOps(home, fleets))
}

func hostOver(ops tmuxOps) *tmuxHost {
	h := &tmuxHost{tmuxOps: ops}
	home := ops.home
	h.host = New(h.tmux, socketIn(home))
	h.focus, h.joins = newFocusDesk(h.tmux), newJoins(h.tmux)
	h.host.focus = h.focus
	h.stalls = h.host.stalls
	h.stalls.name, h.focus.stalls = ops.serverName, h.stalls
	if h.missing {
		h.view = StationOnly(h.host)
	} else {
		h.set = NewSet(h.tmux, home, h.host)
		h.view = h.set
	}
	h.listed, h.lost = h.holding, h.fleetLost
	h.stationLost = func() bool { return !h.host.Known() }
	return h
}

// holding is the servers whose rows or unreadable names include name.
func (h *tmuxHost) holding(name string) []string {
	out := h.view.SocketsOf(name)
	add := func(socket string, unread []string) {
		if slices.Contains(unread, name) && !slices.Contains(out, socket) {
			out = append(out, socket)
		}
	}
	add(h.host.sock, h.host.Unreadable())
	if h.set == nil {
		return out
	}
	socks, unread := h.set.unreadByMember()
	for i, socket := range socks {
		add(socket, unread[i])
	}
	return out
}

// The station keeps Ops' own answers while lost: with its server gone, its sessions are gone too.
func (h *tmuxHost) fleetLost(socket string) bool {
	return h.set != nil && socket != h.host.sock && h.set.State(socket) == MemberLost
}

// StartSession on a fleet brings its server up first, and refuses a name the view or the two servers
// the launch touches hold; another server that is silent holds no launch. The check is not atomic.
func (h *tmuxHost) StartSession(ctx context.Context, spec SessionSpec) (PaneID, error) {
	// Only Run discovers the fleet servers, so a fleet start before it would wait out ctx.
	if spec.Fleet != "" && !h.started.Load() {
		return "", fmt.Errorf("%w: Run has not started", ErrHostUnavailable)
	}
	if err := h.ready(ctx); err != nil {
		return "", err
	}
	socket, err := h.fleetSocket(spec.Fleet)
	if err != nil {
		return "", err
	}
	if h.started.Load() {
		if err := h.AwaitRead(ctx, spec.Fleet); err != nil {
			return "", err
		}
	}
	listed := h.holding(spec.Name)
	asked := slices.Clone(listed)
	for _, s := range []string{h.host.sock, socket} {
		if !slices.Contains(asked, s) {
			asked = append(asked, s)
		}
	}
	yes, silent := h.ask(ctx, asked, spec.Name)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A lost station answers "no" with its server gone, yet it has not been read.
	if spec.Fleet != "" && !h.host.Known() {
		silent = append(silent, h.host.sock)
	}
	if err := h.mayLaunch(spec.Name, socket, yes, silent, listed); err != nil {
		return "", err
	}
	if spec.Fleet != "" {
		if err := h.ensure(ctx, socket); err != nil {
			return "", err
		}
	}
	pane, err := h.startOn(ctx, socket, spec)
	if err == nil && h.started.Load() {
		// So the row is in Snapshot at once; the session has started whether or not this read does.
		if server, ok := h.view.Host(socket); ok {
			_ = server.syncFresh(ctx)
		}
	}
	return pane, err
}

func (h *tmuxHost) EnsureFleet(ctx context.Context, fleet string) error {
	if h.missing {
		return ErrHostUnavailable
	}
	socket, err := h.fleetSocket(fleet)
	if err != nil {
		return err
	}
	return h.ensure(ctx, socket)
}

func (h *tmuxHost) ensure(ctx context.Context, socket string) error {
	if err := h.set.Ensure(ctx, socket); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrHostUnavailable, err)
	}
	return nil
}

// SyncSocket reads one server alone, for a caller that knows where it just wrote; it never waits on another.
func (h *tmuxHost) SyncSocket(ctx context.Context, socket string) error {
	if h.set == nil {
		return ErrHostUnavailable
	}
	return h.set.SyncSocket(ctx, socket)
}

func (h *tmuxHost) Snapshot() ([]Session, map[string]bool) {
	sessions, lost := h.view.Snapshot()
	return encodeRows(sessions), lost
}

func (h *tmuxHost) Subscribe() (<-chan Event, func()) {
	if h.set == nil {
		return h.host.Subscribe()
	}
	return h.set.subscribeLagged()
}

func (h *tmuxHost) Ready() <-chan struct{} { return h.view.Ready() }

func (h *tmuxHost) Known() bool {
	if h.set != nil && !closed(h.set.discovered) {
		return false
	}
	return h.view.Known()
}

func (h *tmuxHost) StationKnown() bool   { return h.host.Known() }
func (h *tmuxHost) Unreadable() []string { return h.view.Unreadable() }

// gate is the socket the view's read gates take for a fleet; "" is no fleet's.
func (h *tmuxHost) gate(fleet string) (string, error) {
	if fleet == "" {
		return "", nil
	}
	// With no fleet list a read can still wait on the fleet's plain socket; only a start refuses.
	if h.fleets == nil {
		return FleetSocket(h.home, fleet, nil)
	}
	return h.fleetSocket(fleet)
}

func (h *tmuxHost) AwaitRead(ctx context.Context, fleet string) error {
	socket, err := h.gate(fleet)
	if err != nil {
		return err
	}
	return h.view.AwaitRead(ctx, socket)
}

func (h *tmuxHost) ReadFor(fleet string) bool {
	socket, err := h.gate(fleet)
	return err == nil && h.view.ReadFor(socket)
}

func (h *tmuxHost) ReadAll() bool             { return h.view.ReadAll() }
func (h *tmuxHost) TakeLate(name string) bool { return h.view.TakeLate(name) }

// Run without a tmux binary has nothing to connect to; every call then answers ErrHostUnavailable.
func (h *tmuxHost) Run(ctx context.Context) {
	if h.missing {
		<-ctx.Done()
		return
	}
	h.started.Store(true)
	var fleets []string
	if h.fleets != nil {
		fleets = h.fleets()
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.set.Run(ctx, fleets)
	}()
	h.host.Run(ctx)
	wg.Wait()
}

// Started closes once Run has got far enough for EnsureFleet not to refuse; it waits on no server.
func (h *tmuxHost) Started() <-chan struct{} {
	if h.set == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	return h.set.entered
}

// Sync reads the station and every server that is up, all at once so a hung one delays no other's read.
func (h *tmuxHost) Sync(ctx context.Context) error {
	if h.missing {
		return ErrHostUnavailable
	}
	servers := []*Host{h.host}
	if h.set != nil {
		socks, members, _, gone := h.set.memberList()
		for i, m := range members {
			if !gone[i] && h.set.State(socks[i]) == MemberUp {
				servers = append(servers, m.host)
			}
		}
	}
	errs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = server.syncFresh(ctx)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// SyncSession takes the view's word for the server, so it also reads one whose session was just ended.
func (h *tmuxHost) SyncSession(ctx context.Context, name string) error {
	if h.missing {
		return ErrHostUnavailable
	}
	var socket string
	if listed := h.holding(name); len(listed) == 1 {
		socket = listed[0]
	} else {
		var err error
		if socket, err = h.holder(ctx, name); err != nil {
			return err
		}
	}
	server, ok := h.view.Host(socket)
	if !ok {
		return fmt.Errorf("%w: %s is not joined", ErrHostUnavailable, socket)
	}
	return server.syncFresh(ctx)
}

// Status is down to the tmux servers: not_answering while any has stopped answering.
func (h *tmuxHost) Status() (HostStatus, <-chan struct{}) {
	sockets, changed := h.stalls.list()
	if len(sockets) > 0 {
		return HostStatus{State: HostNotAnswering}, changed
	}
	return HostStatus{State: HostOK}, changed
}

// NotAnswering names each stalled server's fleet by its key, else by its socket's file name.
func (h *tmuxHost) NotAnswering() []Unanswered {
	sockets, _ := h.stalls.list()
	var out []Unanswered
	for _, socket := range sockets {
		out = append(out, Unanswered{Fleet: h.fleetOf(socket), Socket: socket})
	}
	return out
}

// fleetOf is the key of the fleet whose server is on socket, "" for the station's.
func (o tmuxOps) fleetOf(socket string) string {
	if socket == socketIn(o.home) {
		return ""
	}
	var fleets []string
	if o.fleets != nil {
		fleets = o.fleets()
	}
	for _, f := range fleets {
		if s, err := FleetSocket(o.home, f, fleets); err == nil && s == socket {
			return f
		}
	}
	return strings.TrimSuffix(filepath.Base(socket), ".sock")
}

func (o tmuxOps) serverName(socket string) string {
	if fleet := o.fleetOf(socket); fleet != "" {
		return fleet + " Fleet tmux server"
	}
	return "Station tmux server"
}

// syncFresh is Sync that reads again while a cut row leaves a session unread.
func (h *Host) syncFresh(ctx context.Context) error {
	if err := h.stalls.err(h.sock); err != nil {
		return err
	}
	for range syncReads {
		incomplete, err := h.read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: %v", ErrHostUnavailable, err)
		}
		if !incomplete {
			return nil
		}
	}
	return errors.New("sessionhost: tmux kept answering with cut rows, so the snapshot may miss a write")
}
