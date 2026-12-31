package sessionhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// The wait between attempts to reach a host that did not answer.
const (
	firstRedial = 50 * time.Millisecond
	lastRedial  = 5 * time.Second
)

// retireWithin is how long calls wait for an old host to be retired; it outlasts the client's own bound on that.
const retireWithin = 15 * time.Second

// pipeNoAnswer is ErrNoAnswer in the pipe host's own words.
type pipeNoAnswer struct{}

func (pipeNoAnswer) Error() string { return "the session host did not answer" }

func (pipeNoAnswer) Is(target error) bool {
	return target == ErrNoAnswer || target == context.DeadlineExceeded
}

// pipeHost is the SessionHost over one control connection, shared by its calls and by Run.
type pipeHost struct {
	dial    func(context.Context) (net.Conn, error)
	version string
	// dialing lets one caller dial while the others wait on their own contexts.
	dialing chan struct{}
	// bound ends the wait for a host that does not answer; a test ends it on a signal.
	bound func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	// after times the wait before a redial; a test ends it on a signal.
	after func(time.Duration) <-chan time.Time

	mu   sync.Mutex
	conn *pipeClient
	// source is the connection Run takes events from, and watched is source once it has given a snapshot.
	source, watched *pipeClient
	// mirror is the host's sessions; incoming collects a snapshot until it is whole.
	mirror, incoming map[string]pipeproto.Session
	parts            []byte
	listed           map[string]Session
	isReady, isLost  bool
	// ended is set once Run has returned, after which nothing is dialed.
	ended bool
	ready chan struct{}
	subs  map[chan Event]*pipeSubscriber
	start func(context.Context) (net.Conn, error)
	// absent is set while the dial says no host runs: the sessions are known to be none.
	absent bool
	// outdated is the host too old to use that was met last, until a good hello or a dial that finds none.
	outdated *OutdatedError
	// closing is whether the last dial met a host that had not exited, which a wait that runs out says.
	closing bool
	// changed is closed and replaced when what is known changes.
	changed chan struct{}
	// wake ends Run's wait before the next dial.
	wake chan struct{}
	// retire is what Run does before it reads, and retired is closed once that is over.
	retire  func(context.Context)
	retired chan struct{}
}

type pipeSubscriber struct{ lagged bool }

// PipeHostOption changes how a pipe host behaves.
type PipeHostOption func(*pipeHost)

// StartsHost is how EnsureFleet starts a host when none runs; without it, it only reads.
func StartsHost(start func(context.Context) (net.Conn, error)) PipeHostOption {
	return func(h *pipeHost) { h.start = start }
}

// RetiresFirst is what Run does before it reads, such as ending an old host. EnsureFleet and AwaitRetired
// wait for it, up to a bound.
func RetiresFirst(retire func(context.Context)) PipeHostOption {
	return func(h *pipeHost) { h.retire = retire }
}

// AwaitRetired returns once h is past its RetiresFirst, so that a caller's time bound starts after it. Any other
// SessionHost is past it already.
func AwaitRetired(ctx context.Context, h any) error {
	if r, ok := h.(interface{ AwaitRetired(context.Context) error }); ok {
		return r.AwaitRetired(ctx)
	}
	return nil
}

// NewPipeHost is the SessionHost over the session host pipe, reached through dial.
func NewPipeHost(dial func(context.Context) (net.Conn, error), version string, opts ...PipeHostOption) (SessionHost, error) {
	if dial == nil {
		return nil, errors.New("sessionhost: the pipe host needs a way to reach the host")
	}
	h := &pipeHost{dial: dial, version: version, dialing: make(chan struct{}, 1),
		mirror: map[string]pipeproto.Session{}, listed: map[string]Session{},
		ready: make(chan struct{}), changed: make(chan struct{}), wake: make(chan struct{}, 1), retired: make(chan struct{}), subs: map[chan Event]*pipeSubscriber{}, after: time.After,
		bound: func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, d)
		}}
	for _, o := range opts {
		o(h)
	}
	if h.retire == nil {
		close(h.retired)
	}
	return h, nil
}

// limit is the caller's context when it has a deadline of its own, else one under bound.
func (h *pipeHost) limit(ctx context.Context, within time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return h.bound(ctx, within)
}

// bounded runs a call under limit.
func (h *pipeHost) bounded(ctx context.Context, within time.Duration, call func(context.Context) error) error {
	limited, cancel := h.limit(ctx, within)
	defer cancel()
	err := call(limited)
	if err != nil && limited.Err() != nil && ctx.Err() == nil {
		return pipeNoAnswer{}
	}
	return err
}

// connection is the live control connection, dialed if there is none. It gives up when limited, the caller's context or one under it, ends.
func (h *pipeHost) connection(ctx, limited context.Context) (*pipeClient, error) {
	select {
	case h.dialing <- struct{}{}:
		defer func() { <-h.dialing }()
	case <-limited.Done():
	}
	// Checked after the slot too: select picks either when both are ready.
	if limited.Err() != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unavailable(pipeNoAnswer{})
	}
	h.mu.Lock()
	c, ended := h.conn, h.ended
	h.mu.Unlock()
	if ended {
		return nil, errPipeHostEnded()
	}
	if c != nil && !c.lost() {
		return c, nil
	}
	// Bounded whatever the caller's deadline: a host that accepts and says nothing holds up every caller.
	greeting, cancel := h.bound(limited, answerWithin)
	defer cancel()
	conn, err := h.dial(greeting)
	if err != nil {
		err = unavailable(err)
	} else {
		c, err = newPipeClient(greeting, conn, h.version)
	}
	// A caller that gave up learned nothing of the host.
	if ctx.Err() == nil {
		h.found(err)
	}
	if err != nil {
		if greeting.Err() != nil && ctx.Err() == nil {
			err = unavailable(pipeNoAnswer{})
		}
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		c.close()
		return nil, errPipeHostEnded()
	}
	h.conn = c
	return c, nil
}

// found records whether a dial met a host too old to use.
func (h *pipeHost) found(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closing = errors.Is(err, ErrHostClosing)
	var old *OutdatedError
	// Only a good hello or an empty pipe says that host has gone: one that hangs or closes is still it.
	if !errors.As(err, &old) && err != nil && !errors.Is(err, ErrNoHost) {
		return
	}
	if (old == nil) != (h.outdated == nil) || old != nil && *old != *h.outdated {
		h.outdated = old
		h.tell()
	}
}

// Outdated dials if nothing is connected, so a host replaced or not yet read is judged as it is now.
func (h *pipeHost) Outdated(ctx context.Context) error {
	if h.AwaitRetired(ctx) != nil {
		return nil
	}
	_, err := h.connection(ctx, ctx)
	var old *OutdatedError
	if errors.As(err, &old) {
		return old
	}
	// With no host the watcher may still be backing off from the one that was there.
	if err == nil || errors.Is(err, ErrNoHost) {
		h.redialNow()
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.outdated != nil {
		return h.outdated
	}
	return nil
}

func (h *pipeHost) redialNow() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Status is down for a host that is not there or cannot be read.
func (h *pipeHost) Status() (HostStatus, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	status := HostStatus{State: HostDown}
	switch {
	case h.outdated != nil:
		status = HostStatus{State: HostOutdated, Version: h.outdated.Version}
	case h.watched != nil:
		status = HostStatus{State: HostOK, Version: h.watched.hostVersion}
	}
	return status, h.changed
}

func errPipeHostEnded() error { return unavailable(errors.New("the pipe host has stopped")) }

// Run keeps the sessions and the subscribers current until ctx ends, redialing a lost host.
func (h *pipeHost) Run(ctx context.Context) {
	if h.retire != nil {
		h.retireFirst(ctx)
	}
	wait := time.Duration(0)
	for ctx.Err() == nil {
		c, err := h.connection(ctx, ctx)
		if err == nil {
			if h.watch(ctx, c) {
				wait = 0
				continue
			}
		} else if ctx.Err() == nil {
			h.missed(err)
		}
		wait = min(max(2*wait, firstRedial), lastRedial)
		select {
		case <-ctx.Done():
		case <-h.after(wait):
		case <-h.wake:
			wait = 0
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ended = true
	if h.conn != nil {
		h.conn.close()
	}
}

// retireFirst opens the gate at the bound even if retire has not returned, so a stuck one holds no caller for good.
func (h *pipeHost) retireFirst(ctx context.Context) {
	defer close(h.retired)
	bounded, cancel := h.bound(ctx, retireWithin)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.retire(bounded)
	}()
	select {
	case <-done:
	case <-bounded.Done():
	}
}

func (h *pipeHost) AwaitRetired(ctx context.Context) error {
	select {
	case <-h.retired:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// missed records a failed dial: only ErrNoHost proves there is no host, so only it makes the sessions known.
func (h *pipeHost) missed(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !errors.Is(err, ErrNoHost) {
		if h.absent {
			h.lose()
		}
		return
	}
	if h.absent {
		return
	}
	h.absent = true
	var events []Event
	if h.isLost {
		h.isLost = false
		events = []Event{{Kind: Resumed}}
	}
	h.publish(nil, events...)
	h.known()
}

// known tells waiters the sessions have been read, or are known to be none; the caller holds mu.
func (h *pipeHost) known() {
	if !h.isReady {
		h.isReady = true
		close(h.ready)
	}
	h.tell()
}

// tell wakes everyone waiting on a change of state; the caller holds mu.
func (h *pipeHost) tell() {
	close(h.changed)
	h.changed = make(chan struct{})
}

// watch follows one connection to its end; true if it gave a whole snapshot, so the next dial need not wait.
func (h *pipeHost) watch(ctx context.Context, c *pipeClient) bool {
	read := false
	c.onEvents(func(msg map[string]json.RawMessage) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.source == c && h.receive(msg) {
			read = true
		}
	})
	h.mu.Lock()
	h.source, h.incoming, h.parts = c, nil, nil
	h.mu.Unlock()
	subscribe := func(ctx context.Context) error { return c.call(ctx, pipeproto.OpSubscribe, nil, nil) }
	if h.bounded(ctx, answerWithin, subscribe) == nil {
		select {
		case <-c.done:
		case <-ctx.Done():
		}
	}
	c.close()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.source, h.watched = nil, nil
	if ctx.Err() == nil && h.isReady && !h.isLost {
		h.lose()
	}
	return read
}

// lose forgets the sessions of a host that cannot be read; it closed no ship, so there is one Reset and no removals. The caller holds mu.
func (h *pipeHost) lose() {
	// Cleared so the next dial that finds no host is news again.
	h.isLost, h.absent = true, false
	defer h.tell()
	had := len(h.listed) > 0
	h.mirror, h.listed = map[string]pipeproto.Session{}, map[string]Session{}
	if had {
		h.send(Event{Kind: Reset, Socket: pipeproto.Socket})
	}
}

// receive applies one pushed message, and is true when it completes a snapshot; the caller holds mu.
func (h *pipeHost) receive(msg map[string]json.RawMessage) bool {
	body, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	var kind struct{ Event string }
	if json.Unmarshal(body, &kind) != nil {
		return false
	}
	switch kind.Event {
	case pipeproto.EventPart:
		var part pipeproto.Part
		if json.Unmarshal(body, &part) != nil {
			return false
		}
		h.parts = append(h.parts, part.Data...)
		if !part.Last {
			return false
		}
		var whole map[string]json.RawMessage
		err := json.Unmarshal(h.parts, &whole)
		h.parts = nil
		return err == nil && h.receive(whole)
	case pipeproto.EventLagged:
		h.send(Event{Kind: Lagged})
	case pipeproto.EventSnapshot:
		h.incoming = map[string]pipeproto.Session{}
	case pipeproto.EventReady:
		if h.incoming == nil {
			return false
		}
		names := slices.Concat(slices.Collect(maps.Keys(h.listed)), slices.Collect(maps.Keys(h.incoming)))
		h.mirror, h.incoming = h.incoming, nil
		// Set before anyone can learn of the snapshot, so Sync works from then on.
		h.watched, h.absent = h.source, false
		var first []Event
		if h.isLost {
			h.isLost = false
			first = []Event{{Kind: Resumed}}
		}
		h.publish(names, first...)
		h.known()
		return true
	case pipeproto.EventChange:
		var change pipeproto.Change
		if json.Unmarshal(body, &change) != nil {
			return false
		}
		into := h.mirror
		if h.incoming != nil {
			into = h.incoming
		}
		names := slices.Clone(change.Removed)
		for _, name := range change.Removed {
			delete(into, name)
		}
		for _, s := range change.Sessions {
			into[s.Name] = s
			names = append(names, s.Name)
		}
		if h.incoming == nil {
			h.publish(names)
		}
	}
	return false
}

// publish relists the sessions named and sends the difference, in the tmux host's order; the caller holds mu.
func (h *pipeHost) publish(names []string, events ...Event) {
	slices.Sort(names)
	var removed []Event
	for _, name := range slices.Compact(names) {
		old, had := h.listed[name]
		var s Session
		listed := false
		if found, ok := h.mirror[name]; ok {
			s, listed = pipeRow(found)
		}
		if !listed {
			delete(h.listed, name)
			if had {
				removed = append(removed, Event{Kind: SessionRemoved, Session: name})
			}
			continue
		}
		h.listed[name] = s
		if !had {
			events = append(events, Event{Kind: SessionAdded, Session: name})
		}
		for _, n := range OptionNames() {
			if v := s.Options[n]; v != old.Options[n] {
				events = append(events, Event{Kind: OptionChanged, Session: name, Option: n, Value: v})
			}
		}
		if s.State != old.State {
			events = append(events, Event{Kind: OptionChanged, Session: name, Option: "state", Value: s.State})
		}
		if had && s.PaneDead && !old.PaneDead {
			events = append(events, Event{Kind: PaneDied, Session: name, Status: s.ExitStatus, Signal: s.Signal})
		}
		if had && s.BellStamp != "" && s.BellStamp != old.BellStamp {
			events = append(events, Event{Kind: Bell, Session: name})
		}
	}
	for _, ev := range append(events, removed...) {
		ev.Socket = pipeproto.Socket
		h.send(ev)
	}
}

// send gives a subscriber that dropped an event Lagged before anything later; no send blocks.
func (h *pipeHost) send(ev Event) {
	for ch, sub := range h.subs {
		if ev.Kind == Lagged {
			sub.lagged = true
		}
		if sub.lagged {
			select {
			case ch <- Event{Kind: Lagged}:
				sub.lagged = false
			default:
				continue
			}
		}
		if ev.Kind == Lagged {
			continue
		}
		select {
		case ch <- ev:
		default:
			sub.lagged = true
		}
	}
}

func (h *pipeHost) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, SubscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[ch] = &pipeSubscriber{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, ch)
	}
}

func (h *pipeHost) Snapshot() ([]Session, map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	lost := map[string]bool{}
	if h.isLost {
		lost[pipeproto.Socket] = true
	}
	out := []Session{}
	for _, name := range slices.Sorted(maps.Keys(h.listed)) {
		out = append(out, h.listed[name])
	}
	return out, lost
}

func (h *pipeHost) Ready() <-chan struct{} { return h.ready }

func (h *pipeHost) Known() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isReady && !h.isLost
}

func (h *pipeHost) StationKnown() bool { return h.Known() }

// One server holds every fleet's sessions, so the fleet reads are the station's.
func (h *pipeHost) ReadFor(string) bool { return h.Known() }

func (h *pipeHost) ReadAll() bool { return h.Known() }

func (h *pipeHost) TakeLate(string) bool { return false }

func (h *pipeHost) Unreadable() []string { return []string{} }

func (h *pipeHost) AwaitRead(ctx context.Context, _ string) error {
	return h.await(ctx, func() bool { return h.isReady && !h.isLost })
}

// await returns once is holds, which it asks holding mu.
func (h *pipeHost) await(ctx context.Context, is func() bool) error {
	for {
		h.mu.Lock()
		done, old, changed := is(), h.outdated, h.changed
		h.mu.Unlock()
		if done {
			return nil
		}
		// An outdated host is never read, so waiting for it would only run out the caller's time.
		if old != nil {
			return old
		}
		select {
		case <-changed:
		case <-ctx.Done():
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.closing {
				return fmt.Errorf("%w: %w", ErrHostClosing, ctx.Err())
			}
			return ctx.Err()
		}
	}
}

// EnsureFleet starts a host if this one may and none is being watched, and returns once it has been read.
func (h *pipeHost) EnsureFleet(ctx context.Context, _ string) error {
	if err := h.AwaitRetired(ctx); err != nil {
		return err
	}
	if h.start == nil {
		return h.Sync(ctx)
	}
	h.mu.Lock()
	c := h.watched
	h.mu.Unlock()
	// A host that exited leaves its client watched until Run notices, so one lost before or during the sync is replaced.
	if c != nil && !c.lost() {
		if err := h.sync(ctx, c); err == nil || !c.lost() {
			return err
		}
	}
	err := h.bounded(ctx, answerWithin, func(ctx context.Context) error {
		conn, err := h.start(ctx)
		if err != nil {
			return unavailable(err)
		}
		_ = conn.Close()
		var old *OutdatedError
		if _, err := h.connection(ctx, ctx); errors.As(err, &old) {
			return old
		}
		h.redialNow()
		return h.await(ctx, func() bool { return h.watched != nil && !h.watched.lost() })
	})
	if err != nil {
		return err
	}
	return h.Sync(ctx)
}

func (h *pipeHost) Sync(ctx context.Context) error {
	h.mu.Lock()
	c, absent := h.watched, h.absent
	h.mu.Unlock()
	if absent {
		return nil
	}
	if c == nil {
		return unavailable(errors.New("the host is not being watched"))
	}
	return h.sync(ctx, c)
}

func (h *pipeHost) sync(ctx context.Context, c *pipeClient) error {
	return h.bounded(ctx, answerWithin, func(ctx context.Context) error { return c.call(ctx, pipeproto.OpSync, nil, nil) })
}

func (h *pipeHost) SyncSocket(ctx context.Context, _ string) error { return h.Sync(ctx) }

func (h *pipeHost) SyncSession(ctx context.Context, name string) error {
	if err := h.Sync(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.mirror[name]; !ok {
		return fmt.Errorf("%w: %s", ErrNoSession, name)
	}
	return nil
}
