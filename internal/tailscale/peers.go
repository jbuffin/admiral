package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Peer is another machine in the tailnet status.
type Peer struct {
	DNSName  string // MagicDNS name, no trailing dot
	HostName string
	IPs      []string
	Online   bool
	// KeyExpiry is zero when key expiry is off.
	KeyExpiry time.Time
}

// Peers lists the other machines `tailscale status` knows.
func Peers(ctx context.Context) ([]Peer, error) {
	out, err := run(ctx, timeout, "status", "--json")
	if err != nil {
		return nil, err
	}
	var st struct {
		Peer map[string]struct {
			DNSName      string
			HostName     string
			TailscaleIPs []string
			Online       bool
			KeyExpiry    string
		}
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, fmt.Errorf("tailscale status --json: %w", err)
	}
	peers := make([]Peer, 0, len(st.Peer))
	for _, p := range st.Peer {
		peers = append(peers, Peer{DNSName: strings.TrimSuffix(p.DNSName, "."), HostName: p.HostName, IPs: p.TailscaleIPs, Online: p.Online, KeyExpiry: keyExpiry(p.KeyExpiry)})
	}
	return peers, nil
}

// OwnKeyExpiry is when this machine's key expires, zero when key expiry is off.
func OwnKeyExpiry(ctx context.Context) (time.Time, error) {
	out, err := run(ctx, timeout, "status", "--json")
	if err != nil {
		return time.Time{}, err
	}
	var st struct{ Self struct{ KeyExpiry string } }
	if err := json.Unmarshal(out, &st); err != nil {
		return time.Time{}, fmt.Errorf("tailscale status --json: %w", err)
	}
	return keyExpiry(st.Self.KeyExpiry), nil
}

// Read as text, so a date that can't be parsed doesn't fail the whole status.
func keyExpiry(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
