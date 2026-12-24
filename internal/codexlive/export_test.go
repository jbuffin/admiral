package codexlive

import "net"

// PeerPID is the real read of the socket's peer process.
var PeerPID = peerPID

// WithPeerPID stands in for the read of the socket's peer process.
func WithPeerPID(cfg Config, read func(net.Conn) (int, error)) Config {
	cfg.peerPID = read
	return cfg
}
