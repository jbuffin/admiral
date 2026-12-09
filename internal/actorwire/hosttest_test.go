package actorwire_test

import "github.com/jbuffin/admiral/internal/sessionhost"

// newTestHost is a host on the socket, not yet run.
func newTestHost(tmux, sock string) sessionhost.SessionHost {
	h, _ := sessionhost.StartAt(tmux, sock)
	return h
}
