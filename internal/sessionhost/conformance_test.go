package sessionhost_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
		// A pane id names its own server, "%N@socket".
		run := func(t *testing.T, pane sessionhost.PaneID, verb ...string) string {
			t.Helper()
			id, at, _ := strings.Cut(string(pane), "@")
			args := append([]string{"-S", at}, verb[:len(verb)-1]...)
			args = append(args, "-t", id, verb[len(verb)-1])
			out, err := exec.Command("tmux", args...).CombinedOutput()
			if err != nil {
				t.Fatalf("tmux %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		return conformance.Subject{Host: host, Crash: kill, Fleets: fleets,
			Ops: func() sessionhost.Ops { return sessionhost.Open(home, list) },
			Plant: func(fleet, name string) {
				out, err := exec.Command("tmux", "-f", "/dev/null", "-S", fleetSock(fleet), "new-session", "-d", "-s", name, "/bin/cat").CombinedOutput()
				if err != nil {
					t.Fatalf("planting %q: %v: %s", name, err, out)
				}
			},
			CrashFleet: func(fleet string) { end(fleetSock(fleet)) },
			Stranger: func(t *testing.T, name string) (string, func(string) string) {
				t.Helper()
				dir, err := os.MkdirTemp("/tmp", "shx")
				if err != nil {
					t.Fatal(err)
				}
				other := filepath.Join(dir, "other.sock")
				t.Cleanup(func() {
					end(other)
					_ = os.RemoveAll(dir)
				})
				tmux := func(args ...string) string {
					t.Helper()
					out, err := exec.Command("tmux", append([]string{"-f", "/dev/null", "-S", other}, args...)...).CombinedOutput()
					if err != nil {
						t.Fatalf("tmux %v: %v: %s", args, err, out)
					}
					return strings.TrimSpace(string(out))
				}
				tmux("new-session", "-d", "-s", name, "/bin/cat")
				return other, func(option string) string {
					return tmux("show-options", "-qv", "-t", "="+name+":", sessionhost.Prefix+option)
				}
			},
			CutRows: func() func(string, string, int) func() int {
				sessionhost.StopTimedPolls(host)
				return func(fleet, session string, n int) func() int {
					view, _, _ := sessionhost.TmuxServers(host)
					server, ok := view.Host(fleetSock(fleet))
					if !ok {
						t.Fatalf("the host has not joined the server of fleet %q", fleet)
					}
					return sessionhost.CutRows(server, session, n)
				}
			},
			OwnWindowSize: func(t *testing.T, pane sessionhost.PaneID) string {
				t.Helper()
				return run(t, pane, "show-options", "-wqv", "window-size")
			},
			SetOwnWindowSize: func(t *testing.T, pane sessionhost.PaneID, value string) {
				t.Helper()
				if value == "" {
					run(t, pane, "set-option", "-wu", "window-size")
					return
				}
				id, at, _ := strings.Cut(string(pane), "@")
				if out, err := exec.Command("tmux", "-S", at, "set-option", "-w", "-t", id, "window-size", value).CombinedOutput(); err != nil {
					t.Fatalf("setting window-size: %v\n%s", err, out)
				}
			},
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
