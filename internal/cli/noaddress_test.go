package cli

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestTheNoNetworkAddressLineNamesTheComputer(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "this Mac is reachable only at http://127.0.0.1:8080/", "linux": "this computer is reachable only at http://127.0.0.1:8080/"} {
		t.Cleanup(computer.SetGOOS(goos))
		if got := NoNetworkAddressLine("8080"); !strings.Contains(got, want) || !strings.HasPrefix(got, "On other devices: no network address found; ") {
			t.Errorf("%s: line = %q, want it to hold %q", goos, got, want)
		}
	}
}
