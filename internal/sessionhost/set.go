package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemberState is where one tmux server of a Set stands.
type MemberState int

const (
	MemberAbsent MemberState = iota // not a member: never joined, or not known to the set
	MemberUp
	MemberLost
	MemberGone
)

// defaultProbeTimeout bounds one probe, so a hung server can't block discovery or a member's loop.
const defaultProbeTimeout = 3 * time.Second

// DefaultReadBound is how long a server nobody asked about can hold a caller before it counts as unread. A healthy local
// server is read in milliseconds, and this stays well under the ten seconds a server asked about gets.
const DefaultReadBound = 3 * time.Second

// Set is the station Host plus one member per live Fleet tmux server. The caller runs the station;
// Set.Run runs the fleet members only.
type Set struct {
	// ReadBound is DefaultReadBound unless a test changes it before Run.
	ReadBound time.Duration

	tmux, home string
	station    *Host
	// pollEvery and retryEvery are handed to each member's Host; tests shorten them.
	pollEvery, retryEvery time.Duration
	probeTimeout          time.Duration
	// bound is handed to each member's Host, as pollEvery is.
	bound commandBound
	// probe asks whether a server answers on a socket; tests replace it.
	probe func(ctx context.Context, sock string) (probeResult, error)

	ready     chan struct{}
	entered   chan struct{} // closed once Run has set ctx, so Ensure no longer refuses
	enterOnce sync.Once
	readyOnce sync.Once
	// discovered closes once Run has joined the servers it found, so before it no member list is complete.
	discovered chan struct{}
	discover   sync.Once
	loops      sync.WaitGroup

	mu      sync.Mutex
	ctx     context.Context // Run's, which every member loop lives under
	closed  bool            // Run is ending: no loop starts, so none can race loops.Wait
	members map[string]*member
	subs    map[chan Event]struct{}
	late    map[string]bool // sessions a server already held when it was first read, past its bound
	unclear map[string]bool // sockets whose probe could not say whether a server is there, so none counts as read
	// lagSubs are subscribeLagged's, each with whether it has dropped an event since the last Lagged.
	lagSubs map[chan Event]*subscriber
}

// member is one Fleet tmux server. Its fields below host are guarded by Set.mu.
type member struct {
	host       *Host
	running    bool      // a loop is connected or reconnecting
	gone       bool      // the server died; it stays so until Ensure
	held       []Session // the rows it held when its connection dropped, kept while it is lost
	heldUnread []string  // the unreadable names it held, kept while it is lost
	names      []string  // those rows' names and the unreadable ones: what Gone reports
	run        *memberRun
	joinedLate bool // joined after discovery, so what it already held is not news
}

// memberRun is one start of a member's loop.
type memberRun struct {
	first     chan struct{} // closed after the first read, or the first failure to connect
	firstOnce sync.Once
	overdue   chan struct{} // closed ReadBound after the start
	over      chan struct{} // closed when the loop ends
}

func (r *memberRun) markFirst() { r.firstOnce.Do(func() { close(r.first) }) }

// NewSet may be called before or after station.Run starts.
func NewSet(tmux, home string, station *Host) *Set {
	s := &Set{tmux: tmux, home: home, station: station, pollEvery: PollInterval, retryEvery: time.Second, probeTimeout: defaultProbeTimeout,
		ReadBound: DefaultReadBound, ready: make(chan struct{}), entered: make(chan struct{}), discovered: make(chan struct{}), members: map[string]*member{},
		subs: map[chan Event]struct{}{}, late: map[string]bool{}, unclear: map[string]bool{}}
	station.mu.Lock()
	station.forward = s.publish
	if station.home == "" {
		station.home = home // one bell script for every server
	}
	station.mu.Unlock()
	s.probe = s.probeServer
	return s
}

func (s *Set) publish(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publishLocked(ev)
}

func (s *Set) publishLocked(ev Event) {
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	for ch, sub := range s.lagSubs {
		if sub.lagged {
			select {
			case ch <- Event{Kind: Lagged}:
				sub.lagged = false
			default:
				continue
			}
		}
		select {
		case ch <- ev:
		default:
			sub.lagged = true
		}
	}
}

// subscribeLagged is Subscribe for a subscriber that gets Lagged before any event that follows a drop.
func (s *Set) subscribeLagged() (<-chan Event, func()) {
	ch := make(chan Event, SubscriberBuffer)
	s.mu.Lock()
	if s.lagSubs == nil {
		s.lagSubs = map[chan Event]*subscriber{}
	}
	s.lagSubs[ch] = &subscriber{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.lagSubs, ch)
		s.mu.Unlock()
	}
}

// Subscribe merges every member's events and the set's own Gone; a slow subscriber loses events, as with a Host.
func (s *Set) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, SubscriberBuffer)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

type probeResult int

const (
	probeAnswers probeResult = iota
	probeNone                // nothing listens: the server is dead
	probeUnclear             // a hung server or a path or permission error: it may be alive
)

// probeServer asks the server on sock to list its sessions. It never starts one.
func (s *Set) probeServer(ctx context.Context, sock string) (probeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.probeTimeout)
	defer cancel()
	_, err := NewServer(s.tmux, sock).run(call{ctx: ctx, args: []string{"list-sessions"}})
	res, err := probed(err)
	if res == probeUnclear && ctx.Err() == context.DeadlineExceeded && !errors.Is(err, errRefusing) {
		err = fmt.Errorf("%w (%w)", ErrNoAnswer, err)
	}
	return res, err
}

// probed is what a list-sessions call's end says about its server.
func probed(err error) (probeResult, error) {
	switch {
	case err == nil:
		return probeAnswers, nil
	case noSocketAnswers(err) || strings.Contains(err.Error(), "no server running"):
		return probeNone, nil
	}
	return probeUnclear, err
}

func (s *Set) newMember(sock string) *member {
	h := New(s.tmux, sock)
	h.home, h.pollEvery, h.retryEvery, h.alwaysReset, h.forward = s.home, s.pollEvery, s.retryEvery, true, s.publish
	h.focus, h.bound, h.stalls = s.station.focus, s.bound, s.station.stalls
	m := &member{host: h}
	h.onStall = func() { s.keep(m) }
	h.onRead = func() {
		s.mu.Lock()
		r := m.run
		s.mu.Unlock()
		if r != nil {
			r.markFirst()
		}
	}
	h.onFirst = func(names []string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if m.run != nil && (m.joinedLate || closed(m.run.overdue)) {
			for _, n := range names {
				s.late[n] = true
			}
		}
	}
	return m
}

// keep holds what m's server showed, for as long as it is lost. Only a read since the last drop knows that; a
// failed reconnect knows nothing.
func (s *Set) keep(m *member) {
	h := m.host
	if _, lost := h.Snapshot(); lost {
		return
	}
	held := h.Sessions()
	unread := h.Unreadable()
	names := slices.Concat(sessionNames(held), unread)
	s.mu.Lock()
	m.held, m.names, m.heldUnread = held, names, unread
	s.mu.Unlock()
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// start runs the member's loop under Run's context. s.mu is held.
func (s *Set) start(m *member, noStart bool) {
	r := &memberRun{first: make(chan struct{}), overdue: make(chan struct{}), over: make(chan struct{})}
	m.run, m.running, m.gone = r, true, false
	time.AfterFunc(s.ReadBound, func() { close(r.overdue) })
	s.loops.Add(1)
	go func() {
		defer s.loops.Done()
		defer close(r.over)
		s.loop(s.ctx, m, r, noStart)
	}()
}

// loop keeps the member connected. A drop is lost, with its rows kept; then one probe decides:
// a server that answers is joined again with -N, one that doesn't is gone and the loop ends.
func (s *Set) loop(ctx context.Context, m *member, r *memberRun, noStart bool) {
	h := m.host
	sock := h.sock
	defer r.markFirst() // a loop that never attempted must not hold Ensure or Run's gate
	starts := 1
	for ctx.Err() == nil {
		h.noStart = noStart
		err := h.connect(ctx)
		s.keep(m)
		h.set(nil, nil, false, false)
		r.markFirst()
		if ctx.Err() != nil {
			break
		}
		res, perr := s.probe(ctx, sock)
		if res == probeNone && !noStart && errors.Is(err, errNoPtyStart) && starts < spawnTries {
			log.Printf("admiral: tmux could not open a terminal to start %s (try %d of %d)", sock, starts, spawnTries)
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(starts) * 100 * time.Millisecond):
			}
			starts++
			continue
		}
		if res == probeNone {
			// Gone is published before the member can start again, so a later Resumed never precedes it.
			s.mu.Lock()
			names := slices.Clone(m.names)
			slices.Sort(names)
			names = slices.Compact(names)
			if names == nil {
				names = []string{}
			}
			m.gone, m.running, m.held, m.names, m.heldUnread = true, false, nil, nil, nil
			s.station.stalls.clear(sock)
			s.publishLocked(Event{Kind: Gone, Socket: sock, Sessions: names})
			s.mu.Unlock()
			return
		}
		if !errors.Is(err, ErrNoAnswer) {
			fmt.Fprintf(os.Stderr, "admiral: tmux server %s: %v (probe: %v)\n", sock, err, perr)
		}
		noStart = true
		select {
		case <-ctx.Done():
		case <-time.After(h.retryEvery):
		}
	}
	s.mu.Lock()
	m.running = false
	s.mu.Unlock()
}

func sessionNames(rows []Session) []string {
	names := []string{}
	for _, r := range rows {
		if r.Name != Internal {
			names = append(names, r.Name)
		}
	}
	return names
}

// Run joins the fleet servers that answer and keeps them until ctx ends; it does not run the station.
func (s *Set) Run(ctx context.Context, fleets []string) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.enterOnce.Do(func() { close(s.entered) })
	defer func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.loops.Wait()
	}()

	var found []string
	add := func(sock string) {
		if sock != s.station.sock && !slices.Contains(found, sock) {
			found = append(found, sock)
		}
	}
	// A directory others can write to could hold a planted server, so nothing under it is joined.
	dir, present, err := checkTmuxDirOnly(s.home)
	if err != nil {
		fmt.Fprintf(os.Stderr, "admiral: no fleet tmux server is joined, %s is not safe: %v\n", dir, err)
	} else if present {
		for _, f := range fleets {
			sock, err := FleetSocket(s.home, f, fleets)
			if err != nil {
				fmt.Fprintf(os.Stderr, "admiral: fleet %q has no tmux socket: %v\n", f, err)
				continue
			}
			add(sock)
		}
		listed, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
		for _, sock := range listed {
			add(sock)
		}
		// Only a socket of ours counts: a symlink would join one server twice and a plain file is no server.
		found = slices.DeleteFunc(found, func(sock string) bool { return !ownSocket(sock) })
	}
	results := make([]probeResult, len(found))
	errs := make([]error, len(found))
	var wg sync.WaitGroup
	for i, sock := range found {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.probe(ctx, sock)
			// One that gave no answer is logged once, as probeAgain marks it.
			if res == probeUnclear && !errors.Is(err, ErrNoAnswer) {
				fmt.Fprintf(os.Stderr, "admiral: tmux socket %s is not joined: %v\n", sock, err)
			}
			results[i], errs[i] = res, err
		}()
	}
	wg.Wait()

	firsts := map[string]<-chan struct{}{}
	s.mu.Lock()
	for i, sock := range found {
		if results[i] == probeUnclear && s.members[sock] == nil {
			s.unclear[sock] = true
			s.loops.Add(1)
			go s.probeAgain(ctx, sock, errs[i])
		}
		if results[i] != probeAnswers || s.members[sock] != nil {
			continue
		}
		m := s.newMember(sock)
		s.members[sock] = m
		s.start(m, true)
		firsts[sock] = m.run.first
	}
	s.mu.Unlock()
	s.discover.Do(func() { close(s.discovered) })

	// A slow member holds only this gate, never another member's reads.
	_ = s.station.stalls.until(ctx, s.station.sock, s.station.Ready(), nil, nil)
	for sock, first := range firsts {
		_ = s.station.stalls.until(ctx, sock, first, nil, nil)
	}
	s.readyOnce.Do(func() { close(s.ready) })
	<-ctx.Done()
}

// probeAgain asks until a server that was unclear at discovery answers and is joined, or nothing listens there.
// last is why it was unclear: a server that gave no answer gets one client that waits for it, since each client
// given up stays in its backlog.
func (s *Set) probeAgain(ctx context.Context, sock string, last error) {
	defer s.loops.Done()
	for {
		var res probeResult
		if errors.Is(last, ErrNoAnswer) {
			s.station.stalls.mark(sock, last)
		}
		if errors.Is(last, ErrNoAnswer) && !errors.Is(last, errRefusing) {
			res, last = s.probeWaiting(ctx, sock)
		} else {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.retryEvery):
			}
			res, last = s.probe(ctx, sock)
		}
		if ctx.Err() != nil {
			return
		}
		if res == probeUnclear {
			continue
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if res == probeNone {
			s.station.stalls.clear(sock)
		}
		if res == probeAnswers && s.members[sock] == nil {
			m := s.newMember(sock)
			m.joinedLate = true
			s.members[sock] = m
			s.start(m, true)
		}
		delete(s.unclear, sock)
		return
	}
}

// probeWaiting is probeServer that waits for as long as ctx lasts.
func (s *Set) probeWaiting(ctx context.Context, sock string) (probeResult, error) {
	unbounded := NewServer(s.tmux, sock).withBound(func(parent context.Context) (context.Context, context.CancelFunc) {
		return parent, func() {}
	})
	_, err := unbounded.run(call{ctx: ctx, args: []string{"list-sessions"}})
	return probed(err)
}

// Ensure starts the fleet server on socket if it is not up, and returns after its first read.
func (s *Set) Ensure(ctx context.Context, socket string) error {
	if socket == s.station.sock {
		return fmt.Errorf("%s is the station's socket, not a fleet's", socket)
	}
	dir, err := EnsureTmuxDir(s.home)
	if err != nil {
		return err
	}
	if filepath.Dir(socket) != dir {
		return fmt.Errorf("%s is outside %s", socket, dir)
	}
	// tmux would follow a link to whatever server it names; discovery takes no such path either.
	if _, err := os.Lstat(socket); !errors.Is(err, fs.ErrNotExist) && !ownSocket(socket) {
		return fmt.Errorf("%s is not a socket of yours, so no fleet server is started on it", socket)
	}
	// Before any member is made: a stalled server is sent no client.
	if err := s.station.stalls.err(socket); err != nil {
		return err
	}
	s.mu.Lock()
	if s.ctx == nil || s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return fmt.Errorf("the set is not running")
	}
	m := s.members[socket]
	if m == nil {
		m = s.newMember(socket)
		s.members[socket] = m
	}
	if !m.running {
		s.start(m, false)
	}
	run := m.run
	s.mu.Unlock()

	if err := s.station.stalls.until(ctx, socket, run.first, nil, nil); err != nil {
		return err
	}
	tick := time.NewTicker(s.pollEvery)
	defer tick.Stop()
	for {
		_, changed := s.station.stalls.list()
		if err := s.station.stalls.err(socket); err != nil {
			return err
		}
		switch s.State(socket) {
		case MemberUp:
			return nil
		case MemberGone, MemberAbsent:
			return fmt.Errorf("tmux server on %s did not start", socket)
		}
		select {
		case <-tick.C:
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Set) State(socket string) MemberState {
	if socket == s.station.sock {
		return upOrLost(s.station)
	}
	s.mu.Lock()
	m := s.members[socket]
	var gone bool
	if m != nil {
		gone = m.gone
	}
	s.mu.Unlock()
	switch {
	case m == nil:
		return MemberAbsent
	case gone:
		return MemberGone
	}
	return upOrLost(m.host)
}

func upOrLost(h *Host) MemberState {
	if h.Known() {
		return MemberUp
	}
	return MemberLost
}

// Sessions is every member's rows, each with its Socket. A lost member's rows are those it held.
func (s *Set) Sessions() []Session {
	out := s.station.Sessions()
	s.mu.Lock()
	socks := make([]string, 0, len(s.members))
	for sock := range s.members {
		socks = append(socks, sock)
	}
	sort.Strings(socks)
	members := make([]*member, len(socks))
	held := make([][]Session, len(socks))
	for i, sock := range socks {
		members[i] = s.members[sock]
		held[i] = members[i].held
	}
	s.mu.Unlock()
	for i, m := range members {
		rows, lost := m.host.Snapshot()
		if lost {
			rows = held[i]
		}
		out = append(out, rows...)
	}
	return out
}

// SocketOf names the one member that holds the session; ok is false when none or several do.
func (s *Set) SocketOf(name string) (socket string, ok bool) {
	for _, row := range s.Sessions() {
		if row.Name != name {
			continue
		}
		if socket != "" && socket != row.Socket {
			return "", false
		}
		socket = row.Socket
	}
	return socket, socket != ""
}

func (s *Set) Host(socket string) (*Host, bool) {
	if socket == s.station.sock {
		return s.station, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.members[socket]; m != nil {
		return m.host, true
	}
	return nil, false
}

// MemberKnown is Known for one member; a gone member is known and empty.
func (s *Set) MemberKnown(socket string) bool {
	if socket == s.station.sock {
		return s.station.Known()
	}
	s.mu.Lock()
	m := s.members[socket]
	s.mu.Unlock()
	if m == nil {
		return false
	}
	return s.State(socket) == MemberGone || m.host.Known()
}

// Known is true when the station is known and every fleet member is known or gone.
func (s *Set) Known() bool {
	if !s.station.Known() {
		return false
	}
	s.mu.Lock()
	socks := make([]string, 0, len(s.members))
	for sock := range s.members {
		socks = append(socks, sock)
	}
	s.mu.Unlock()
	for _, sock := range socks {
		if !s.MemberKnown(sock) {
			return false
		}
	}
	return true
}

// Ready closes once the station is ready and every member joined at Run has finished its first attempt.
func (s *Set) Ready() <-chan struct{} { return s.ready }

// AwaitRead waits until the station and the server on socket have been read, and every other member has been read, is
// gone or is past its ReadBound. A socket that is no member's, "" included, is not waited for. It fails at once when
// the station or the server on socket has stopped answering.
func (s *Set) AwaitRead(ctx context.Context, socket string) error {
	stalled := s.station.stalls
	for _, ch := range []<-chan struct{}{s.discovered, s.station.Ready()} {
		if err := stalled.until(ctx, s.station.sock, ch, nil, nil); err != nil {
			return err
		}
	}
	if err := stalled.err(socket); err != nil {
		return err
	}
	type wait struct{ read, over, overdue <-chan struct{} }
	waits := map[string]wait{}
	s.mu.Lock()
	for sock, m := range s.members {
		w := wait{read: m.host.Ready(), over: m.run.over, overdue: m.run.overdue}
		if sock == socket {
			w.overdue = nil
		}
		waits[sock] = w
	}
	s.mu.Unlock()
	for sock, w := range waits {
		// Another server that has stopped answering is not waited for.
		if err := stalled.until(ctx, sock, w.read, w.over, w.overdue); err != nil && (sock == socket || ctx.Err() != nil) {
			return err
		}
	}
	return nil
}

// ReadFor is AwaitRead's question without the wait, except that a socket still unclear is unread; the station must also not be lost.
func (s *Set) ReadFor(socket string) bool { return s.read(socket, true) }

// ReadAll is whether no server's sessions are still unknown: every member has been read once or is gone, and no socket's
// probe was unclear. Only then does a ship missing from the list mean there is none.
func (s *Set) ReadAll() bool { return s.read("", false) }

func (s *Set) read(socket string, bounded bool) bool {
	if !closed(s.discovered) || !s.station.Known() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for sock := range s.unclear {
		if s.members[sock] == nil && (!bounded || sock == socket) {
			return false
		}
	}
	for sock, m := range s.members {
		if m.gone || closed(m.host.Ready()) || bounded && sock != socket && closed(m.run.overdue) {
			continue
		}
		return false
	}
	return true
}

// TakeLate reports, once, that a session was already there when its server was first read past the bound, so it is
// not news.
func (s *Set) TakeLate(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	late := s.late[name]
	delete(s.late, name)
	return late
}
