package sessionhost_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

// The Model tier of the conformance suite, against tmux.
func TestConformanceModelOnTmux(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		t.Helper()
		// A short home: macOS limits a socket path to 104 bytes.
		home, err := os.MkdirTemp("/tmp", "shc")
		if err != nil {
			t.Fatal(err)
		}
		fleets := []string{"alpha", "beta"}
		list := func() []string { return fleets }
		sock := filepath.Join(home, "tmux.sock")
		fleetSock := func(fleet string) string {
			path, err := sessionhost.FleetSocket(home, fleet, fleets)
			if err != nil {
				t.Fatal(err)
			}
			return path
		}
		end := func(socket string) { _ = exec.Command("tmux", "-S", socket, "kill-server").Run() }
		kill := func() { end(sock) }
		t.Cleanup(func() {
			kill()
			servers, _ := filepath.Glob(filepath.Join(home, "tmux", "*.sock"))
			for _, s := range servers {
				end(s)
			}
			_ = os.RemoveAll(home)
		})
		host := sessionhost.Start(home, list)
		return conformance.Subject{Host: host, Crash: kill, Fleets: fleets,
			Ops: func() sessionhost.Ops { return sessionhost.Open(home, list) },
			Plant: func(fleet, name string) {
				out, err := exec.Command("tmux", "-f", "/dev/null", "-S", fleetSock(fleet), "new-session", "-d", "-s", name, "/bin/cat").CombinedOutput()
				if err != nil {
					t.Fatalf("planting %q: %v: %s", name, err, out)
				}
			},
			CrashFleet: func(fleet string) { end(fleetSock(fleet)) },
			Hold: func() {
				_, station, ok := sessionhost.TmuxServers(host)
				if !ok {
					t.Fatal("TmuxServers does not know the host Start made")
				}
				station.HoldReconnect = func(ctx context.Context) { <-ctx.Done() }
			},
		}
	})
}
