package sessionhost

import (
	"context"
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

// Set is the station Host plus one member per live Fleet tmux server. Stub: the implementer fills it in.
type Set struct {
	tmux, home string
	station    *Host
	// pollEvery and retryEvery are handed to each member's Host; tests shorten them.
	pollEvery, retryEvery time.Duration
	ready                 chan struct{}
}

func NewSet(tmux, home string, station *Host) *Set {
	return &Set{tmux: tmux, home: home, station: station, pollEvery: PollInterval, retryEvery: time.Second, ready: make(chan struct{})}
}

// Run joins the fleet servers that answer and keeps them until ctx ends; it does not run the station.
func (s *Set) Run(ctx context.Context, fleets []string) {
	close(s.ready)
	<-ctx.Done()
}

// Ensure starts the fleet server on socket if it is not up, and returns after its first read.
func (s *Set) Ensure(ctx context.Context, socket string) error { return nil }

func (s *Set) State(socket string) MemberState { return MemberAbsent }

// Sessions is every member's rows, each with its Socket.
func (s *Set) Sessions() []Session { return nil }

// SocketOf names the one member that holds the session; ok is false when none or several do.
func (s *Set) SocketOf(name string) (socket string, ok bool) { return "", false }

func (s *Set) Host(socket string) (*Host, bool) { return nil, false }

// MemberKnown is Known for one member; a gone member is known and empty.
func (s *Set) MemberKnown(socket string) bool { return false }

// Known is true when the station is known and every fleet member is known or gone.
func (s *Set) Known() bool { return false }

func (s *Set) Ready() <-chan struct{} { return s.ready }

func (s *Set) Subscribe() (<-chan Event, func()) { return make(chan Event), func() {} }
