package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Peer is another machine in the tailnet status.
type Peer struct {
	DNSName  string // MagicDNS name, no trailing dot
	HostName string
	IPs      []string
	Online   bool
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
		}
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, fmt.Errorf("tailscale status --json: %w", err)
	}
	peers := make([]Peer, 0, len(st.Peer))
	for _, p := range st.Peer {
		peers = append(peers, Peer{DNSName: strings.TrimSuffix(p.DNSName, "."), HostName: p.HostName, IPs: p.TailscaleIPs, Online: p.Online})
	}
	return peers, nil
}
