package tailscale

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Whois against the shape the real `tailscale whois --json` prints.

const (
	whoisIP       = "100.64.0.21"
	whoisUntagged = `{"Node":{"ID":4001,"StableID":"nLaptop11CNTRL","Name":"laptop.tailnet-fake.ts.net.","Addresses":["100.64.0.21/32"]},` +
		`"UserProfile":{"ID":1001,"LoginName":"alice@example.com","DisplayName":"Alice"},"CapMap":{}}`
	whoisTagged = `{"Node":{"ID":4002,"StableID":"nBuild22CNTRL","Name":"ci.tailnet-fake.ts.net.","Addresses":["100.64.0.21/32"],"Tags":["tag:server"]},` +
		`"UserProfile":{"ID":2002,"LoginName":"tagged-devices","DisplayName":"Tagged Devices"},"CapMap":{}}`
)

func whoisAnswers(t *testing.T, json string) string {
	t.Helper()
	dir := fakeOnPath(t)
	if err := os.Mkdir(filepath.Join(dir, "whois"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, filepath.Join("whois", whoisIP+".json"), json)
	return dir
}

func TestWhoisNamesTheNodeAndLogin(t *testing.T) {
	cases := []struct {
		name, json, stableID, node, login string
		tags                              []string
	}{
		{"an untagged node", whoisUntagged, "nLaptop11CNTRL", "laptop.tailnet-fake.ts.net", "alice@example.com", nil},
		{"a tagged node", whoisTagged, "nBuild22CNTRL", "ci.tailnet-fake.ts.net", "tagged-devices", []string{"tag:server"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := whoisAnswers(t, c.json)
			got, err := Whois(context.Background(), whoisIP)
			if err != nil {
				t.Fatalf("Whois: %v", err)
			}
			if got.StableID != c.stableID || strings.TrimSuffix(got.Name, ".") != c.node || got.Login != c.login ||
				len(got.Tags) != len(c.tags) || len(c.tags) > 0 && !reflect.DeepEqual(got.Tags, c.tags) {
				t.Errorf("Whois = %+v, want %s %s %s tags %v", got, c.stableID, c.node, c.login, c.tags)
			}
			if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); string(calls) != "whois --json "+whoisIP+"\n" {
				t.Errorf("calls %q, want one whois --json", calls)
			}
		})
	}
}

func TestWhoisFails(t *testing.T) {
	cases := []struct{ name, json, ip string }{
		{"an address tailscale does not know", whoisUntagged, "100.64.0.99"},
		{"output that is not JSON", "not json", whoisIP},
		{"an answer with no node", `{}`, whoisIP},
		{"not an address", whoisUntagged, "--help"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			whoisAnswers(t, c.json)
			if got, err := Whois(context.Background(), c.ip); err == nil {
				t.Errorf("Whois(%q) = %+v, want an error", c.ip, got)
			}
		})
	}
}
