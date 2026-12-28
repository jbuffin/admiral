package sessionhost

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// stalls is the tmux servers, by socket, that have stopped answering; a nil one holds none.
type stalls struct {
	mu      sync.Mutex
	sockets map[string]bool
	changed chan struct{} // closed and replaced on every change
}

func newStalls() *stalls {
	return &stalls{sockets: map[string]bool{}, changed: make(chan struct{})}
}

func (s *stalls) mark(socket string) {
	if s.put(socket, true) {
		log.Printf("admiral: the tmux server on %s has stopped answering; its ships are kept", socket)
	}
}

func (s *stalls) clear(socket string) { s.put(socket, false) }

func (s *stalls) put(socket string, stalled bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sockets[socket] == stalled {
		return false
	}
	if stalled {
		s.sockets[socket] = true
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
	defer s.mu.Unlock()
	if !s.sockets[socket] {
		return nil
	}
	name := "Station tmux server"
	if filepath.Base(filepath.Dir(socket)) == "tmux" {
		name = strings.TrimSuffix(filepath.Base(socket), ".sock") + " Fleet tmux server"
	}
	return &stalledError{server: name}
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

type stalledError struct{ server string }

func (e *stalledError) Error() string {
	return "the " + e.server + " has stopped answering, and its ships are kept"
}

func (e *stalledError) Is(target error) bool {
	return target == ErrHostUnavailable || target == ErrNoAnswer
}
