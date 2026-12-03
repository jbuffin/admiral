package tailscale

import (
	"context"
	"reflect"
	"sort"
	"testing"
)

// Peers against the shape of `tailscale status --json`.

func TestPeersNamesEveryOtherMachine(t *testing.T) {
	dir := fakeOnPath(t)
	put(t, dir, "status.json", `{"BackendState":"Running","Self":{"DNSName":"me.tailnet-fake.ts.net."},"Peer":{`+
		`"nodekey:a":{"DNSName":"studio.tailnet-fake.ts.net.","HostName":"Studio","TailscaleIPs":["100.64.0.11","fd7a:115c:a1e0::11"],"Online":true},`+
		`"nodekey:b":{"DNSName":"laptop.tailnet-fake.ts.net.","HostName":"Laptop","TailscaleIPs":["100.64.0.12"],"Online":false}}}`)
	got, err := Peers(context.Background())
	if err != nil {
		t.Fatalf("Peers: %v", err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].DNSName < got[j].DNSName })
	want := []Peer{
		{DNSName: "laptop.tailnet-fake.ts.net", HostName: "Laptop", IPs: []string{"100.64.0.12"}},
		{DNSName: "studio.tailnet-fake.ts.net", HostName: "Studio", IPs: []string{"100.64.0.11", "fd7a:115c:a1e0::11"}, Online: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Peers = %+v, want %+v", got, want)
	}
}

func TestPeersFailsWhenStatusIsNotJSON(t *testing.T) {
	dir := fakeOnPath(t)
	put(t, dir, "status.json", "not json")
	if got, err := Peers(context.Background()); err == nil {
		t.Errorf("Peers = %+v, want an error", got)
	}
}
