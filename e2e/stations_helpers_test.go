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
	"time"
)

// Stations on one fake tailnet, and the stand-in for the tailscale serve in front of each.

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
	// seed writes into the station's home before its Admiral starts.
	seed func(t *testing.T, home string)
	// world, when set, lets the station launch fake harness ships: its config, environment and directories.
	world *world
	// keyExpiry, when set, is when this station's Tailscale key expires.
	keyExpiry time.Time
}

type station struct {
	*tsProc
	rig  *tsRig // rig.dir is the station's FAKETS_DIR
	node tailnetNode
}

func startStations(t *testing.T, a, b stationSpec) (*station, *station) {
	t.Helper()
	m := startMesh(t, a, b)
	return m.stations[0], m.stations[1]
}

type mesh struct {
	stations []*station
	// fronts[i][j] is the tailscale serve of station j, as requests from station i pass through it.
	fronts [][]string
}

// startMesh runs Admirals named station-a, station-b and so on, on loopback with Tailscale mode on. Each allows every
// station's login, lists the others under Peer, resolves their tailnet IPs with whois and calls them through their fronts.
// Each home is short enough for its tmux socket, which t.TempDir under a long test name is not.
func startMesh(t *testing.T, specs ...stationSpec) mesh {
	t.Helper()
	var nodes []tailnetNode
	var logins []string
	for i, s := range specs {
		login := s.login
		if login == "" {
			login = tsLogin
		}
		display, _, _ := strings.Cut(login, "@")
		nodes = append(nodes, tailnetNode{dns: "station-" + string(rune('a'+i)) + ".tailnet-fake.ts.net", ip: fmt.Sprintf("100.64.0.%d", 11+i), login: login, displayName: display})
		if !slices.Contains(logins, login) {
			logins = append(logins, login)
		}
	}
	userID := func(n tailnetNode) int { return 1001 + slices.Index(logins, n.login) }

	var rigs []*tsRig
	for i, self := range nodes {
		r := newTSRig(t)
		home, err := os.MkdirTemp("/tmp", "adm")
		if err != nil {
			t.Fatal(err)
		}
		leash(t, home)
		// Registered before start, so it runs after Admiral stops and its tmux is killed.
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		r.home, r.logins = home, logins
		r.world = specs[i].world
		r.writeStatus(tsStatus(func(m map[string]any) {
			me := m["Self"].(map[string]any)
			me["DNSName"], me["UserID"], me["TailscaleIPs"] = self.dns+".", userID(self), []string{self.ip}
			if e := specs[i].keyExpiry; !e.IsZero() {
				me["KeyExpiry"] = e.Format(time.RFC3339)
			}
			m["CertDomains"] = []string{self.dns}
			users, peers := map[string]any{}, map[string]any{}
			for _, n := range nodes {
				users[fmt.Sprint(userID(n))] = map[string]any{"ID": userID(n), "LoginName": n.login}
				if n.dns != self.dns {
					peers["nodekey:"+n.dns] = map[string]any{"DNSName": n.dns + ".", "TailscaleIPs": []string{n.ip}, "UserID": userID(n), "Online": true}
				}
			}
			m["User"], m["Peer"] = users, peers
		}))
		r.writeServe(proxyHost(self.dns+":443", 443, r.port))
		for _, n := range nodes {
			if n.dns != self.dns {
				putWhois(t, r.dir, n)
			}
		}
		rigs = append(rigs, r)
	}

	m := mesh{fronts: make([][]string, len(specs))}
	for i := range specs {
		m.fronts[i] = make([]string, len(specs))
		for j := range specs {
			if i != j {
				// The port is read per request: a station that loses its port at start moves to another.
				m.fronts[i][j] = serveFrontOf(t, func() string { return "http://127.0.0.1:" + rigs[j].port }, nodes[i])
			}
		}
	}
	for i, spec := range specs {
		r := rigs[i]
		var peers []string
		for j, n := range nodes {
			if i != j {
				peers = append(peers, n.dns+"="+m.fronts[i][j])
			}
		}
		// Unset, every station is named Admiral, and a group refuses two of one name.
		r.env = []string{"ADMIRAL_STATION_TEST_PEERS=" + strings.Join(peers, ","), "ADMIRAL_COMPUTER_NAME_TEST=Station " + string(rune('A'+i))}
		if spec.env != nil {
			var first *station
			if i > 0 {
				first = m.stations[0]
			}
			// Last wins, so a spec can replace what the mesh set.
			r.env = append(r.env, spec.env(first, nodes[i])...)
		}
		if spec.seed != nil {
			spec.seed(t, r.home)
		}
		m.stations = append(m.stations, &station{tsProc: r.start(true, false), rig: r, node: nodes[i]})
	}
	return m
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
	return serveFrontOf(t, func() string { return upstream }, from)
}

func serveFrontOf(t *testing.T, upstream func() string, from tailnetNode) string {
	t.Helper()
	front := httptest.NewServer(&httputil.ReverseProxy{
		Transport: noProxy(),
		// Rewrite, unlike Director, drops the client's X-Forwarded-For and adds none of its own.
		Rewrite: func(r *httputil.ProxyRequest) {
			target, err := url.Parse(upstream())
			if err != nil {
				t.Errorf("front upstream: %v", err)
				return
			}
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
