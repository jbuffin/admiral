package proctree

import "net/netip"

// ConnectionOwner is AcceptedOwner over the machine's own TCP table and processes.
func ConnectionOwner(port int, client netip.AddrPort, pane PaneProcess) Owner {
	return 0
}

// ListenerOwner judges what listens on port, IPv4 or IPv6, before anything connects.
func ListenerOwner(port int, pane PaneProcess) Owner {
	return 0
}
