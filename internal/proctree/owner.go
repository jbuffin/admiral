package proctree

import (
	"net/netip"
	"time"
)

// Owner is whether a listener or a connection is a pane's, as far as that can be told.
type Owner int

const (
	OwnerPane    Owner = iota + 1
	OwnerOther         // known to be someone else's
	OwnerUnknown       // can't tell: a client may read from it and never answers
)

// PaneProcess is a pane's process; a zero Created is not known.
type PaneProcess struct {
	PID     int
	Created time.Time
}

// TCPRow is one row of the machine's TCP table and the process that holds it.
type TCPRow struct {
	Local, Remote netip.AddrPort
	PID           int
}

// AcceptedOwner judges the process that accepted the connection from client to 127.0.0.1:port.
func AcceptedOwner(rows []TCPRow, port int, client netip.AddrPort, pane PaneProcess,
	parent func(int) (int, bool), created func(int) (time.Time, bool)) Owner {
	return 0
}
