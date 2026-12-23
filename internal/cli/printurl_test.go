// The URL the service commands print follows the platform's default listen address.
package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestServiceURLSendsOtherDevicesToTheLANOnlyWhereAdmiralListensThere(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			prev := serviceOS
			serviceOS = goos
			t.Cleanup(func() { serviceOS = prev })
			t.Cleanup(computer.SetGOOS(goos))
			t.Setenv("ADMIRAL_HOME", t.TempDir())
			t.Setenv("ADMIRAL_LAN_IP", "192.0.2.7")
			var out bytes.Buffer

			if err := printURL(IO{Out: &out, Err: &out}); err != nil {
				t.Fatal(err)
			}

			lan := strings.Contains(out.String(), "http://192.0.2.7:7420/")
			pair := strings.Contains(out.String(), "admiral pair")
			if want := goos != "windows"; lan != want || pair != want {
				t.Errorf("LAN URL %v, pair hint %v, want both %v:\n%s", lan, pair, want, out.String())
			}
		})
	}
}
