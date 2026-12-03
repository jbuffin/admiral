package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fake tailscale's whois, run directly: its cue is whois/<ip>.json under FAKETS_DIR, the stdout for that address.

// runFakeTS runs the fake tailscale with dir as FAKETS_DIR.
func runFakeTS(t *testing.T, dir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	fake, err := filepath.Abs(filepath.Join("testdata", "faketailscale", "tailscale"))
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	cmd := exec.CommandContext(testCtx(t), fake, args...)
	cmd.Env = append(os.Environ(), "FAKETS_DIR="+dir)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return out.String(), errOut.String(), code
}

func fakeTSJSON(t *testing.T, dir string, args ...string) map[string]any {
	t.Helper()
	out, errOut, code := runFakeTS(t, dir, args...)
	var m map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &m) != nil {
		t.Fatalf("tailscale %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), code, out, errOut)
	}
	return m
}

const (
	whoisUntagged = `{"Node":{"StableID":"n-laptop","Name":"laptop.tailnet-fake.ts.net.","Addresses":["100.64.0.21/32"]},"UserProfile":{"ID":1001,"LoginName":"alice@example.com","DisplayName":"Alice"},"CapMap":{}}`
	whoisTagged   = `{"Node":{"StableID":"n-ci","Name":"ci.tailnet-fake.ts.net.","Addresses":["100.64.0.22/32"],"Tags":["tag:server"]},"UserProfile":{"ID":2002,"LoginName":"tagged-devices","DisplayName":"Tagged Devices"},"CapMap":{}}`
	whoisV6       = `{"Node":{"StableID":"n-six","Name":"six.tailnet-fake.ts.net.","Addresses":["fd7a:115c:a1e0::21/128"]},"UserProfile":{"ID":1001,"LoginName":"alice@example.com","DisplayName":"Alice"},"CapMap":{}}`
)

func whoisDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "whois"), 0o755); err != nil {
		t.Fatal(err)
	}
	for ip, body := range map[string]string{"100.64.0.21": whoisUntagged, "100.64.0.22": whoisTagged, "fd7a:115c:a1e0::21": whoisV6} {
		if err := os.WriteFile(filepath.Join(dir, "whois", ip+".json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestFakeTailscaleWhoisAnswersEachConfiguredAddress(t *testing.T) {
	t.Parallel()
	dir := whoisDir(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"untagged", []string{"whois", "--json", "100.64.0.21"}, whoisUntagged},
		{"tagged", []string{"whois", "--json", "100.64.0.22"}, whoisTagged},
		{"address with a port", []string{"whois", "--json", "100.64.0.21:51234"}, whoisUntagged},
		{"IPv6, whose last group is not a port", []string{"whois", "--json", "fd7a:115c:a1e0::21"}, whoisV6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var want map[string]any
			if err := json.Unmarshal([]byte(c.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := fakeTSJSON(t, dir, c.args...); !reflect.DeepEqual(got, want) {
				t.Errorf("tailscale %v = %v, want %v", c.args, got, want)
			}
		})
	}
}

// --json is optional; the fake's text form is not pinned, only that it names the node and login.
func TestFakeTailscaleWhoisWithoutJSONFlag(t *testing.T) {
	t.Parallel()
	out, errOut, code := runFakeTS(t, whoisDir(t), "whois", "100.64.0.21")
	if code != 0 || !strings.Contains(out, "laptop.tailnet-fake.ts.net") || !strings.Contains(out, "alice@example.com") {
		t.Errorf("whois without --json: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestFakeTailscaleWhoisRefusesAnUnknownAddress(t *testing.T) {
	t.Parallel()
	dir := whoisDir(t)
	out, errOut, code := runFakeTS(t, dir, "whois", "--json", "100.64.0.99")
	if code != 1 || out != "" || !strings.Contains(errOut, "peer not found") {
		t.Errorf("unknown address: exit %d, stdout %q, stderr %q; want exit 1 and peer not found", code, out, errOut)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if string(calls) != "whois --json 100.64.0.99\n" {
		t.Errorf("calls %q, want the whois call", calls)
	}
}

func TestFakeTailscaleWhoisRefusesAnInvalidAddress(t *testing.T) {
	t.Parallel()
	dir := whoisDir(t)
	// A file each traversal would reach if the address went into a path unchecked.
	for _, name := range []string{"secret.json", filepath.Join("whois", "...json")} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"leaked":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, addr := range []string{"../secret", "..", "100.64.0.21/32"} {
		out, errOut, code := runFakeTS(t, dir, "whois", "--json", addr)
		if code != 1 || out != "" || !strings.Contains(errOut, "400 Bad Request: invalid 'addr' parameter") {
			t.Errorf("address %q: exit %d, stdout %q, stderr %q; want exit 1 and the 400 line", addr, code, out, errOut)
		}
	}
}
