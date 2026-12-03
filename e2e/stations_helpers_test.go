package e2e

import (
	"fmt"
	"mime"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Two stations on one fake tailnet, and the stand-in for the tailscale serve in front of each.

// tailnetNode is a machine as whois reports it and as serve names it in a request's headers.
type tailnetNode struct {
	dns         string // FQDN without the trailing dot
	ip          string // tailnet IPv4
	login       string
	displayName string
	tagged      bool // whois reports tags and the tagged-devices profile; serve sends no identity headers
}

type stationSpec struct {
	login string // empty means tsLogin
	// env adds to this station's environment; first is the station already started, nil for the first.
	env func(first *station, self tailnetNode) []string
}

type station struct {
	*tsProc
	rig  *tsRig // rig.dir is the station's FAKETS_DIR
	node tailnetNode
}

// startStations runs two Admirals on loopback with Tailscale mode on, each allowing both stations' logins,
// listing the other under Peer in its status and resolving the other's tailnet IP with whois.
// Each home is short enough for its tmux socket, which t.TempDir under a long test name is not.
func startStations(t *testing.T, a, b stationSpec) (*station, *station) {
	t.Helper()
	node := func(name, ip string, s stationSpec) tailnetNode {
		login := s.login
		if login == "" {
			login = tsLogin
		}
		display, _, _ := strings.Cut(login, "@")
		return tailnetNode{dns: name + ".tailnet-fake.ts.net", ip: ip, login: login, displayName: display}
	}
	nodes := [2]tailnetNode{node("station-a", "100.64.0.11", a), node("station-b", "100.64.0.12", b)}
	logins := []string{nodes[0].login}
	if nodes[1].login != nodes[0].login {
		logins = append(logins, nodes[1].login)
	}
	userID := func(n tailnetNode) int { return 1001 + slices.Index(logins, n.login) }

	var stations [2]*station
	for i, self := range nodes {
		other := nodes[1-i]
		r := newTSRig(t)
		home, err := os.MkdirTemp("/tmp", "adm")
		if err != nil {
			t.Fatal(err)
		}
		// Registered before start, so it runs after Admiral stops and its tmux is killed.
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		r.home, r.logins = home, logins
		r.writeStatus(tsStatus(func(m map[string]any) {
			me := m["Self"].(map[string]any)
			me["DNSName"], me["UserID"], me["TailscaleIPs"] = self.dns+".", userID(self), []string{self.ip}
			m["CertDomains"] = []string{self.dns}
			users := map[string]any{}
			for _, n := range nodes {
				users[fmt.Sprint(userID(n))] = map[string]any{"ID": userID(n), "LoginName": n.login}
			}
			m["User"] = users
			m["Peer"] = map[string]any{"nodekey:" + other.dns: map[string]any{
				"DNSName": other.dns + ".", "TailscaleIPs": []string{other.ip}, "UserID": userID(other), "Online": true,
			}}
		}))
		r.writeServe(proxyHost(self.dns+":443", 443, r.port))
		putWhois(t, r.dir, other)
		if env := [2]stationSpec{a, b}[i].env; env != nil {
			r.env = env(stations[0], self)
		}
		stations[i] = &station{tsProc: r.start(true, false), rig: r, node: self}
	}
	return stations[0], stations[1]
}

// stableID is the node id whois reports, which a station record binds on.
func stableID(n tailnetNode) string {
	name, _, _ := strings.Cut(n.dns, ".")
	return "n-" + name
}

// putWhois makes the fake tailscale in dir resolve n's IP to n, in the real whois shape.
func putWhois(t *testing.T, dir string, n tailnetNode) {
	t.Helper()
	node := map[string]any{"StableID": stableID(n), "Name": n.dns + ".", "Addresses": []string{n.ip + "/32"}}
	profile := map[string]any{"ID": 1001, "LoginName": n.login, "DisplayName": n.displayName}
	if n.tagged {
		node["Tags"] = []string{"tag:server"}
		profile = map[string]any{"ID": 2002, "LoginName": "tagged-devices", "DisplayName": "Tagged Devices"}
	}
	if err := os.MkdirAll(filepath.Join(dir, "whois"), 0o755); err != nil {
		t.Fatal(err)
	}
	(&tsRig{t: t, dir: dir}).writeJSON(filepath.Join("whois", n.ip+".json"), map[string]any{"Node": node, "UserProfile": profile, "CapMap": map[string]any{}})
}

// serveFront is the tailscale serve that requests from one node pass through on the way to upstream; it returns the front's base URL.
func serveFront(t *testing.T, upstream string, from tailnetNode) string {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(&httputil.ReverseProxy{
		Transport: noProxy(),
		// Rewrite, unlike Director, drops the client's X-Forwarded-For and adds none of its own.
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			for k := range r.Out.Header {
				if strings.HasPrefix(k, "Tailscale-User-") {
					delete(r.Out.Header, k)
				}
			}
			r.Out.Header.Set("X-Forwarded-For", from.ip)
			if !from.tagged {
				r.Out.Header.Set("Tailscale-User-Login", mime.QEncoding.Encode("utf-8", from.login))
				r.Out.Header.Set("Tailscale-User-Name", mime.QEncoding.Encode("utf-8", from.displayName))
			}
		},
	})
	t.Cleanup(front.Close)
	return front.URL
}
