package tailscale

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"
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

// keyExpiries are the forms KeyExpiry takes on a machine in the status; one with key expiry off has none.
var keyExpiries = []struct {
	name, field string
	want        time.Time
}{
	{"a date", `,"KeyExpiry":"2027-03-03T12:00:00Z"`, time.Date(2027, 3, 3, 12, 0, 0, 0, time.UTC)},
	{"absent", ``, time.Time{}},
	{"null", `,"KeyExpiry":null`, time.Time{}},
	{"the zero time", `,"KeyExpiry":"0001-01-01T00:00:00Z"`, time.Time{}},
	{"not a date", `,"KeyExpiry":"soon"`, time.Time{}},
}

func TestPeersReadsWhenEachMachinesKeyExpires(t *testing.T) {
	for _, c := range keyExpiries {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeOnPath(t)
			put(t, dir, "status.json", `{"Peer":{"nodekey:a":{"DNSName":"studio.tailnet-fake.ts.net."`+c.field+`},"nodekey:b":{"DNSName":"laptop.tailnet-fake.ts.net."}}}`)
			got, err := Peers(context.Background())
			if err != nil || len(got) != 2 {
				t.Fatalf("Peers = %+v, %v, want both machines", got, err)
			}
			sort.Slice(got, func(i, j int) bool { return got[i].DNSName < got[j].DNSName })
			if e := got[1].KeyExpiry; !e.Equal(c.want) {
				t.Errorf("studio's key expires %v, want %v", e, c.want)
			}
			if e := got[0].KeyExpiry; !e.IsZero() {
				t.Errorf("laptop's key expires %v, want none", e)
			}
		})
	}
}

func TestOwnKeyExpiryReadsThisMachines(t *testing.T) {
	for _, c := range keyExpiries {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeOnPath(t)
			put(t, dir, "status.json", `{"Self":{"DNSName":"me.tailnet-fake.ts.net."`+c.field+`},"Peer":{"nodekey:a":{"DNSName":"studio.tailnet-fake.ts.net.","KeyExpiry":"2031-01-01T12:00:00Z"}}}`)
			got, err := OwnKeyExpiry(context.Background())
			// A date that can't be read may be an error or no date.
			if !got.Equal(c.want) || (err != nil && c.name != "not a date") {
				t.Errorf("OwnKeyExpiry = %v, %v, want %v", got, err, c.want)
			}
		})
	}
}

func TestOwnKeyExpiryFailsWhenStatusIsNotJSON(t *testing.T) {
	dir := fakeOnPath(t)
	put(t, dir, "status.json", "not json")
	if got, err := OwnKeyExpiry(context.Background()); err == nil {
		t.Errorf("OwnKeyExpiry = %v, want an error", got)
	}
}
