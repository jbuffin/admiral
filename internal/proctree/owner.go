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
	// Connected is when the connection was made, as a FILETIME; 0 when the table read doesn't say.
	Connected uint64
}

// AcceptedOwner judges the process that accepted the connection from client to 127.0.0.1:port.
func AcceptedOwner(rows []TCPRow, port int, client netip.AddrPort, pane PaneProcess,
	parent func(int) (int, bool), created func(int) (time.Time, bool)) Owner {
	server := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(port))
	for _, r := range rows {
		if unmapped(r.Local) == server && unmapped(r.Remote) == unmapped(client) {
			return underPane(r.PID, pane, parent, created)
		}
	}
	return OwnerUnknown
}

// clientProcess is the row of the client's end of the connection from client to server,
// and false unless exactly one row is, naming a process.
func clientProcess(rows []TCPRow, client, server netip.AddrPort) (TCPRow, bool) {
	var row TCPRow
	found := 0
	for _, r := range rows {
		if unmapped(r.Local) == unmapped(client) && unmapped(r.Remote) == unmapped(server) {
			row, found = r, found+1
		}
	}
	return row, found == 1 && row.PID > 0
}

// unmapped writes an IPv4 address the same whether the IPv4 or the IPv6 table held it.
func unmapped(a netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(a.Addr().Unmap(), a.Port()) }

// underPane walks up from pid. Each creation time is carried to the next step, so a reused id can't slip in between reads,
// and only a chain that ends without meeting the pane is someone else's.
func underPane(pid int, pane PaneProcess, parent func(int) (int, bool), created func(int) (time.Time, bool)) Owner {
	if pane.PID <= 0 || pane.Created.IsZero() || pid <= 0 {
		return OwnerUnknown
	}
	at, ok := created(pid)
	if !ok {
		return OwnerUnknown
	}
	for range maxAncestors {
		if pid == pane.PID && at.Equal(pane.Created) {
			return OwnerPane
		}
		up, ok := parent(pid)
		if !ok {
			return OwnerUnknown
		}
		if up <= 0 {
			return OwnerOther
		}
		upAt, ok := created(up)
		if !ok || !upAt.Before(at) {
			return OwnerUnknown
		}
		pid, at = up, upAt
	}
	return OwnerUnknown
}
