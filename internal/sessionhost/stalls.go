package sessionhost

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"sync"
)

// stalls is the tmux servers, by socket, that have stopped answering; a nil one holds none.
type stalls struct {
	// name is how a server is named to the engineer; it is called without mu.
	name    func(socket string) string
	mu      sync.Mutex
	sockets map[string]int // the process that still serves a refusing socket, 0 when unknown
	changed chan struct{}  // closed and replaced on every change
}

func newStalls() *stalls {
	return &stalls{sockets: map[string]int{}, changed: make(chan struct{})}
}

// mark notes that the server on socket has stopped answering; why is the error that said so, if any.
func (s *stalls) mark(socket string, why error) {
	var e *stalledError
	process := 0
	if errors.As(why, &e) {
		process = e.process
	}
	if s.put(socket, true, process) {
		log.Printf("admiral: the tmux server on %s has stopped answering; its ships are kept", socket)
	}
}

func (s *stalls) clear(socket string) { s.put(socket, false, 0) }

func (s *stalls) put(socket string, stalled bool, process int) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	known, had := s.sockets[socket]
	if had == stalled {
		if had && known == 0 {
			s.sockets[socket] = process
		}
		return false
	}
	if stalled {
		s.sockets[socket] = process
	} else {
		delete(s.sockets, socket)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return true
}

// list is the stalled sockets, and a channel closed when they change.
func (s *stalls) list() ([]string, <-chan struct{}) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.sockets)), s.changed
}

// err refuses a call on a server that has stopped answering, else nil.
func (s *stalls) err(socket string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	process, stalled := s.sockets[socket]
	s.mu.Unlock()
	if !stalled {
		return nil
	}
	name := "tmux server on " + socket
	if s.name != nil {
		name = s.name(socket)
	}
	return &stalledError{server: name, process: process}
}

// until waits for one of the channels, a nil one never closing, unless the server on socket stops answering first.
func (s *stalls) until(ctx context.Context, socket string, a, b, c <-chan struct{}) error {
	for {
		_, changed := s.list()
		if err := s.err(socket); err != nil {
			return err
		}
		// What has already happened is never answered with the context's end.
		if closed(a) || closed(b) || closed(c) {
			return nil
		}
		select {
		case <-a:
		case <-b:
		case <-c:
		case <-changed:
			continue
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
}

type stalledError struct {
	server   string
	refusing bool // its socket refuses connections
	process  int  // still serving that socket, 0 when unknown
}

func (e *stalledError) Error() string {
	text := "the " + e.server + " has stopped answering, and its ships are kept"
	if e.process != 0 {
		text += " (process " + strconv.Itoa(e.process) + " still serves its socket)"
	}
	return text
}

func (e *stalledError) Is(target error) bool {
	return target == ErrHostUnavailable || target == ErrNoAnswer || e.refusing && target == errRefusing
}
