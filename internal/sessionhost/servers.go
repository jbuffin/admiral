package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Servers is one view over every tmux server Admiral reads: the station and the Fleet tmux servers.
// *Set implements it, and so does the station-only adapter StationOnly.
type Servers interface {
	Sessions() []Session
	// Snapshot is every member's rows, each with its Socket; lost is true per socket whose member is lost.
	Snapshot() (sessions []Session, lost map[string]bool)
	// Unreadable is the merged unreadable names, including the names a lost member held.
	Unreadable() []string
	Sync(ctx context.Context) error
	Refresh()
	Subscribe() (<-chan Event, func())
	Ready() <-chan struct{}
	Known() bool
	MemberKnown(socket string) bool
	// AwaitRead, ReadFor, ReadAll and TakeLate are *Set's.
	AwaitRead(ctx context.Context, socket string) error
	ReadFor(socket string) bool
	ReadAll() bool
	TakeLate(name string) bool
	Host(socket string) (*Host, bool)
	// SocketsOf is every socket whose member holds the name.
	SocketsOf(name string) []string
}

// StationOnly is the view over one Host; it never calls NewSet.
func StationOnly(h *Host) Servers { return stationOnly{h} }

type stationOnly struct{ h *Host }

func (v stationOnly) Sessions() []Session { return v.h.Sessions() }
func (v stationOnly) Snapshot() ([]Session, map[string]bool) {
	rows, lost := v.h.Snapshot()
	if lost {
		return rows, map[string]bool{v.h.sock: true}
	}
	return rows, nil
}
func (v stationOnly) Unreadable() []string              { return v.h.Unreadable() }
func (v stationOnly) Sync(ctx context.Context) error    { return v.h.Sync(ctx) }
func (v stationOnly) Refresh()                          { v.h.Refresh() }
func (v stationOnly) Subscribe() (<-chan Event, func()) { return v.h.Subscribe() }
func (v stationOnly) Ready() <-chan struct{}            { return v.h.Ready() }
func (v stationOnly) Known() bool                       { return v.h.Known() }
func (v stationOnly) MemberKnown(sock string) bool      { return sock == v.h.sock && v.h.Known() }
func (v stationOnly) AwaitRead(ctx context.Context, _ string) error {
	select {
	case <-v.h.Ready():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (v stationOnly) ReadFor(string) bool  { return v.h.Known() }
func (v stationOnly) ReadAll() bool        { return v.h.Known() }
func (v stationOnly) TakeLate(string) bool { return false }
func (v stationOnly) Host(sock string) (*Host, bool) {
	if sock == v.h.sock {
		return v.h, true
	}
	return nil, false
}
func (v stationOnly) SocketsOf(name string) []string {
	for _, r := range v.h.Sessions() {
		if r.Name == name {
			return []string{v.h.sock}
		}
	}
	return nil
}

var _ Servers = (*Set)(nil)

// memberList is every member in socket order, with the rows each held while lost.
func (s *Set) memberList() (socks []string, ms []*member, held [][]Session, gone []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sock := range s.members {
		socks = append(socks, sock)
	}
	sort.Strings(socks)
	for _, sock := range socks {
		m := s.members[sock]
		ms = append(ms, m)
		held = append(held, m.held)
		gone = append(gone, m.gone)
	}
	return
}

// unreadByMember is the unreadable names of each member that is not gone, in socket order; a lost one holds those it had.
func (s *Set) unreadByMember() (socks []string, unread [][]string) {
	all, ms, _, gone := s.memberList()
	for i, m := range ms {
		if gone[i] {
			continue
		}
		names := m.host.Unreadable()
		if s.State(all[i]) == MemberLost {
			s.mu.Lock()
			names = m.heldUnread
			s.mu.Unlock()
		}
		socks, unread = append(socks, all[i]), append(unread, names)
	}
	return
}

// Snapshot is every member's rows; a gone member is neither listed nor lost, though its own Host says lost.
func (s *Set) Snapshot() (sessions []Session, lost map[string]bool) {
	lost = map[string]bool{}
	rows, stLost := s.station.Snapshot()
	sessions = rows
	if stLost {
		lost[s.station.sock] = true
	}
	socks, ms, held, gone := s.memberList()
	for i, m := range ms {
		if gone[i] {
			continue
		}
		rows, _ := m.host.Snapshot()
		if s.State(socks[i]) == MemberLost {
			rows = held[i]
			lost[socks[i]] = true
		}
		sessions = append(sessions, rows...)
	}
	return sessions, lost
}

// Unreadable is the merged unreadable names, with those a lost member held.
func (s *Set) Unreadable() []string {
	out := s.station.Unreadable()
	socks, ms, _, gone := s.memberList()
	for i, m := range ms {
		if gone[i] {
			continue
		}
		names := m.host.Unreadable()
		if s.State(socks[i]) == MemberLost {
			s.mu.Lock()
			names = m.heldUnread
			s.mu.Unlock()
		}
		out = append(out, names...)
	}
	return out
}

// Sync reads every member that is up, all at once so a hung one holds none of the others, and joins the errors.
func (s *Set) Sync(ctx context.Context) error {
	socks, ms, _, gone := s.memberList()
	errs := make([]error, len(ms)+1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		errs[0] = s.station.Sync(ctx)
	}()
	for i, m := range ms {
		if gone[i] || s.State(socks[i]) != MemberUp {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i+1] = m.host.Sync(ctx)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// SyncSocket is Sync for one server, so the caller never waits on another's.
func (s *Set) SyncSocket(ctx context.Context, socket string) error {
	if socket == s.station.sock {
		return s.station.Sync(ctx)
	}
	s.mu.Lock()
	m := s.members[socket]
	s.mu.Unlock()
	if m == nil {
		return fmt.Errorf("%s is not a server of the set", socket)
	}
	return m.host.Sync(ctx)
}

// Refresh asks every member for a fresh read.
func (s *Set) Refresh() {
	s.station.Refresh()
	_, ms, _, gone := s.memberList()
	for i, m := range ms {
		if !gone[i] {
			m.host.Refresh()
		}
	}
}

// SocketsOf is every socket whose member holds the name.
func (s *Set) SocketsOf(name string) []string {
	var out []string
	for _, row := range s.Sessions() {
		if row.Name == name && !slices.Contains(out, row.Socket) {
			out = append(out, row.Socket)
		}
	}
	return out
}

// Resolver finds the tmux server a ship runs on. It runs one Sync when the ship is not listed yet,
// then returns an error naming the sockets when the ship is on none or on two.
type Resolver func(ship string) (socket string, srv Server, h *Host, err error)

// NewResolver resolves through view and builds the Server with the tmux binary.
func NewResolver(view Servers, tmux string) Resolver {
	return func(ship string) (string, Server, *Host, error) {
		socks := view.SocketsOf(ship)
		if len(socks) == 0 {
			// A ship launched within the last poll isn't listed yet.
			ctx, cancel := context.WithTimeout(context.Background(), defaultProbeTimeout)
			_ = view.Sync(ctx)
			cancel()
			socks = view.SocketsOf(ship)
		}
		switch len(socks) {
		case 0:
			return "", Server{}, nil, fmt.Errorf("no ship named %q on any tmux server", ship)
		case 1:
		default:
			slices.Sort(socks)
			return "", Server{}, nil, fmt.Errorf("ship %q is on more than one tmux server: %s", ship, strings.Join(socks, ", "))
		}
		h, _ := view.Host(socks[0])
		return socks[0], NewServer(tmux, socks[0]), h, nil
	}
}

// ReadHome reads the station socket and every <home>/tmux/*.sock that passes the directory and socket
// checks, with plain list reads that start no server, and fills Session.Socket. The sockets are read at
// once, each to its own deadline; one socket's error drops only its rows, and the errors are joined.
func ReadHome(tmux, home string) ([]Session, error) {
	return readHome(tmux, home, defaultProbeTimeout, readOnce)
}

func readHome(tmux, home string, timeout time.Duration, read func(ctx context.Context, tmux, sock string) ([]Session, error)) ([]Session, error) {
	socks := []string{filepath.Join(home, "tmux.sock")}
	dir, present, err := checkTmuxDirOnly(home)
	var errs []error
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("fleet tmux servers under %s are not read: %w", dir, err))
	case present:
		listed, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
		for _, sock := range listed {
			if ownSocket(sock) {
				socks = append(socks, sock)
			}
		}
	}
	rows := make([][]Session, len(socks))
	failed := make([]error, len(socks))
	var wg sync.WaitGroup
	for i, sock := range socks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			rows[i], failed[i] = read(ctx, tmux, sock)
		}()
	}
	wg.Wait()
	var out []Session
	for i, sock := range socks {
		if failed[i] != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sock, failed[i]))
			continue
		}
		for _, r := range rows[i] {
			r.Socket = sock
			out = append(out, r)
		}
	}
	return out, errors.Join(errs...)
}

// SocketOfShip is the one socket holding the name in rows, or an error naming both on a clash or none.
func SocketOfShip(rows []Session, name string) (string, error) {
	var socks []string
	for _, r := range rows {
		if r.Name == name && !slices.Contains(socks, r.Socket) {
			socks = append(socks, r.Socket)
		}
	}
	switch len(socks) {
	case 0:
		return "", fmt.Errorf("no ship named %q on any tmux server", name)
	case 1:
		return socks[0], nil
	}
	slices.Sort(socks)
	return "", fmt.Errorf("ship %q is on more than one tmux server: %s", name, strings.Join(socks, ", "))
}
