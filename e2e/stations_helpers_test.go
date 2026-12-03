package e2e

import "testing"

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
	t.Fatalf("startStations is not built yet")
	return nil, nil
}

// putWhois makes the fake tailscale in dir resolve n's IP to n, in the real whois shape.
func putWhois(t *testing.T, dir string, n tailnetNode) {
	t.Helper()
	t.Fatalf("putWhois is not built yet")
}

// serveFront is the tailscale serve that requests from one node pass through on the way to upstream; it returns the front's base URL.
func serveFront(t *testing.T, upstream string, from tailnetNode) string {
	t.Helper()
	t.Fatalf("serveFront is not built yet")
	return ""
}
