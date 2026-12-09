package sessionhost

import "context"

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
	Host(socket string) (*Host, bool)
	// SocketsOf is every socket whose member holds the name.
	SocketsOf(name string) []string
}

// StationOnly is the view over one Host; it never calls NewSet.
func StationOnly(h *Host) Servers { return stationOnly{h} }

type stationOnly struct{ h *Host }

func (stationOnly) Sessions() []Session                    { return nil }
func (stationOnly) Snapshot() ([]Session, map[string]bool) { return nil, nil }
func (stationOnly) Unreadable() []string                   { return nil }
func (stationOnly) Sync(context.Context) error             { return nil }
func (stationOnly) Refresh()                               {}
func (stationOnly) Subscribe() (<-chan Event, func())      { return make(chan Event), func() {} }
func (stationOnly) Ready() <-chan struct{}                 { return make(chan struct{}) }
func (stationOnly) Known() bool                            { return false }
func (stationOnly) MemberKnown(string) bool                { return false }
func (stationOnly) Host(string) (*Host, bool)              { return nil, false }
func (stationOnly) SocketsOf(string) []string              { return nil }

var _ Servers = (*Set)(nil)

func (s *Set) Snapshot() (sessions []Session, lost map[string]bool) { return nil, nil }
func (s *Set) Unreadable() []string                                 { return nil }
func (s *Set) Sync(ctx context.Context) error                       { return nil }
func (s *Set) Refresh()                                             {}
func (s *Set) SocketsOf(name string) []string                       { return nil }

// Resolver finds the tmux server a ship runs on. It runs one Sync when the ship is not listed yet,
// then returns an error naming the sockets when the ship is on none or on two.
type Resolver func(ship string) (socket string, srv Server, h *Host, err error)

// NewResolver resolves through view and builds the Server with the tmux binary.
func NewResolver(view Servers, tmux string) Resolver {
	return func(string) (string, Server, *Host, error) { return "", Server{}, nil, errNotBuilt }
}

// ReadHome reads the station socket and every <home>/tmux/*.sock that passes the directory and socket
// checks, with plain list reads that start no server, and fills Session.Socket.
func ReadHome(tmux, home string) ([]Session, error) { return nil, errNotBuilt }

// SocketOfShip is the one socket holding the name in rows, or an error naming both on a clash or none.
func SocketOfShip(rows []Session, name string) (string, error) { return "", errNotBuilt }

var errNotBuilt = errorString("not built yet")

type errorString string

func (e errorString) Error() string { return string(e) }
