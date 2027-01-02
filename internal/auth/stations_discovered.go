package auth

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// Long enough for a slow Mac to answer, short enough for a person waiting on the picker.
	discoveryDeadline = 10 * time.Second
	// Each machine costs a tailscale subprocess and an HTTPS call.
	discoveryAtOnce = 8
	maxDiscovered   = 200
)

// The name reaches a URL and a page, and each tailnet decides what it holds.
var dnsNameChars = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)

// WithDiscoveryDeadline bounds how long the discovered list waits for the tailnet's machines.
func WithDiscoveryDeadline(d time.Duration) Option {
	return func(a *Auth) { a.discoveryDeadline = d }
}

type discoveredMac struct {
	DNSName   string `json:"dnsName"`
	ShortName string `json:"shortName"`
	HostName  string `json:"hostName"`
	OK        bool   `json:"ok"`
	Reason    string `json:"reason"`
	Warning   string `json:"warning,omitempty"`
}

// serveDiscovered lists the tailnet's machines that could be added, each with the check it failed.
func (a *Auth) serveDiscovered(w http.ResponseWriter, r *http.Request) {
	if !mayAddStations(w, r) {
		return
	}
	// Another site's page could otherwise make this Mac call every machine on the tailnet.
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "another site can't list the machines to add"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.discoveryDeadline)
	defer cancel()
	peers, logins, no := a.tailnet(ctx)
	if no != nil {
		writeJSON(w, no.status, map[string]string{"error": no.reason})
		return
	}
	found := make([]*discoveredMac, len(peers))
	slots := make(chan struct{}, discoveryAtOnce)
	var wg sync.WaitGroup
	for i, p := range peers {
		if !dnsNameChars.MatchString(p.DNSName) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			// select picks at random when a slot and the deadline are both ready.
			if ctx.Err() != nil {
				return
			}
			found[i] = a.discover(ctx, p, logins)
		}()
	}
	wg.Wait()
	list := []discoveredMac{}
	for _, m := range found {
		if m != nil {
			list = append(list, *m)
		}
	}
	slices.SortFunc(list, func(x, y discoveredMac) int { return strings.Compare(x.DNSName, y.DNSName) })
	writeJSON(w, http.StatusOK, map[string]any{"discovered": list[:min(len(list), maxDiscovered)]})
}

// discover is nil for a machine the list leaves out: a paired one, or one that is not Admiral.
func (a *Auth) discover(ctx context.Context, p TailnetPeer, logins []string) *discoveredMac {
	node, err := a.whoisPeer(ctx, p)
	// Past the deadline a failed whois says nothing about the machine, which may be a paired station.
	if (err != nil && ctx.Err() != nil) || a.pairedNode(node.StableID) {
		return nil
	}
	no := a.checkPeer(ctx, p.DNSName, p, node, err, logins)
	if no != nil && no.notAdmiral {
		return nil
	}
	short, _, _ := strings.Cut(p.DNSName, ".")
	m := &discoveredMac{DNSName: p.DNSName, ShortName: short, HostName: cleanName(p.HostName), OK: no == nil}
	if no != nil {
		m.Reason = no.reason
	} else {
		m.Warning = a.keyWarning(p.DNSName, p.KeyExpiry)
	}
	return m
}

func (a *Auth) pairedNode(nodeID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.stations, func(s *stationRecord) bool { return s.NodeID == nodeID })
}
