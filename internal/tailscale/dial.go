package tailscale

import (
	"context"
	"net"
	"strings"
	"time"
)

// Each step before the last address is bounded, so they fit a station listing's deadline.
const dialStep = time.Second

// Dialer connects to a station by its tailnet name, and by the address Tailscale lists when name lookup fails.
type Dialer struct {
	Peers func(context.Context) ([]Peer, error)
	// Lookup and Dial default to the system's own.
	Lookup func(ctx context.Context, host string) ([]string, error)
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

// LookupError says a station's name could not be looked up and the tailnet gave no address for it.
// It wraps nothing: a DNS timeout would otherwise pass for the call's own deadline.
type LookupError struct{ Name string }

func (e *LookupError) Error() string {
	return "can't look up " + e.Name + " · check Tailscale on this computer"
}

// DialContext fits http.Transport.DialContext.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) != nil {
		return dial(ctx, network, addr)
	}
	ips := d.lookup(ctx, host)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		name := strings.TrimSuffix(host, ".")
		ips = d.addresses(ctx, name)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, &LookupError{Name: name}
		}
	}
	slow := ""
	for _, ip := range ips[:len(ips)-1] {
		at := net.JoinHostPort(ip, port)
		step, cancel := context.WithTimeout(ctx, dialStep)
		conn, err := dial(step, network, at)
		cutOff := step.Err() != nil
		cancel()
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		if cutOff && slow == "" {
			slow = at
		}
	}
	conn, err := dial(ctx, network, net.JoinHostPort(ips[len(ips)-1], port))
	// The limit only let the others have a turn, so a slow address is not given up for it.
	if err != nil && slow != "" && ctx.Err() == nil {
		return dial(ctx, network, slow)
	}
	return conn, err
}

// lookup is the name's addresses, none when it cannot be looked up.
func (d *Dialer) lookup(ctx context.Context, host string) []string {
	lookup := d.Lookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupHost
	}
	ctx, cancel := context.WithTimeout(ctx, dialStep)
	defer cancel()
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil
	}
	return ips
}

// addresses are what Tailscale lists for the machine with that whole DNS name, none when its status cannot be read.
func (d *Dialer) addresses(ctx context.Context, name string) []string {
	ctx, cancel := context.WithTimeout(ctx, dialStep)
	defer cancel()
	peers, err := d.Peers(ctx)
	if err != nil {
		return nil
	}
	for _, p := range peers {
		if strings.EqualFold(strings.TrimSuffix(p.DNSName, "."), name) {
			return p.IPs
		}
	}
	return nil
}
