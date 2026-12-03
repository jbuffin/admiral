package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
)

// Node is the tailnet machine behind an address.
type Node struct {
	StableID string
	Name     string // MagicDNS name, no trailing dot
	Login    string
	Tags     []string
}

// Whois asks tailscale which tailnet node holds ip.
func Whois(ctx context.Context, ip string) (Node, error) {
	// Anything else would reach the CLI as a flag or another argument form.
	if net.ParseIP(ip) == nil {
		return Node{}, fmt.Errorf("whois: %q is not an IP address", ip)
	}
	out, err := run(ctx, timeout, "whois", "--json", ip)
	if err != nil {
		return Node{}, err
	}
	var v struct {
		Node struct {
			StableID string
			Name     string
			Tags     []string
		}
		UserProfile struct{ LoginName string }
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return Node{}, fmt.Errorf("whois: %w", err)
	}
	if v.Node.StableID == "" {
		return Node{}, errors.New("whois: no node in the answer")
	}
	return Node{StableID: v.Node.StableID, Name: strings.TrimSuffix(v.Node.Name, "."), Login: v.UserProfile.LoginName, Tags: v.Node.Tags}, nil
}
