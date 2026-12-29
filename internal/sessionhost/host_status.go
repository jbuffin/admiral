package sessionhost

import (
	"context"
	"fmt"
)

// The states of a session host, as a client is told them.
const (
	HostOK       = "ok"
	HostOutdated = "outdated"
	HostDown     = "down"
	// HostNotAnswering is a host with a tmux server that has stopped answering.
	HostNotAnswering = "not_answering"
)

// HostStatus is what is known of the session host: its state, and its version where it gave one.
type HostStatus struct {
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
}

// OutdatedError is a host whose hello names a protocol too old to use. An operation one host lacks is only
// ErrHostOutdated.
type OutdatedError struct {
	Version  string
	Protocol int
}

func (e *OutdatedError) Error() string {
	return fmt.Sprintf("%s: it speaks protocol %d, and %d is the oldest usable", ErrHostOutdated, e.Protocol, minHostProtocol)
}

func (e *OutdatedError) Is(target error) bool { return target == ErrHostOutdated }

// Outdated is the OutdatedError of the host that is there, else nil. It asks the host unless one is already
// connected, so it is right before the first read. Only a pipe host can be outdated.
func Outdated(ctx context.Context, h any) error {
	if o, ok := h.(interface{ Outdated(context.Context) error }); ok {
		return o.Outdated(ctx)
	}
	return nil
}

// StatusOf is h's status and a channel closed when it may have changed; false for a host that reports none.
func StatusOf(h any) (HostStatus, <-chan struct{}, bool) {
	if s, ok := h.(interface {
		Status() (HostStatus, <-chan struct{})
	}); ok {
		status, changed := s.Status()
		return status, changed, true
	}
	return HostStatus{}, nil, false
}

// Unanswered is one tmux server that has stopped answering; Fleet is "" for the station's.
type Unanswered struct{ Fleet, Socket string }

// NotAnsweringOf is h's tmux servers that have stopped answering, none for a host that cannot say.
func NotAnsweringOf(h any) []Unanswered {
	if s, ok := h.(interface{ NotAnswering() []Unanswered }); ok {
		return s.NotAnswering()
	}
	return nil
}
