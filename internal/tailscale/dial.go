package tailscale

import (
	"context"
	"errors"
	"net"
)

// Dialer connects to a station by its tailnet name when name lookup fails.
type Dialer struct {
	Peers  func(context.Context) ([]Peer, error)
	Lookup func(ctx context.Context, host string) ([]string, error)
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

// LookupError says a station's name could not be looked up and the tailnet gave no address for it.
type LookupError struct{ Name string }

func (e *LookupError) Error() string { return "not implemented" }

// DialContext fits http.Transport.DialContext.
func (d *Dialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("not implemented")
}
