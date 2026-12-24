// Windows listens on loopback unless --listen opens the LAN, and then prints the firewall command.
package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/tailscale"
)

func TestWindowsListensOnLoopbackByDefault(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"version":1,"fleets":{"w":{"name":"W","claude":{}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, env, explicit, want string }{
		{"no flag", "", "", "127.0.0.1:7420"},
		{"ADMIRAL_PORT", "7499", "", "127.0.0.1:7499"},
		{"LAN mode by --listen", "", "0.0.0.0:7420", "0.0.0.0:7420"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ADMIRAL_PORT", c.env)
			if got := listenAddr("windows", c.explicit, cfg, false); got != c.want {
				t.Errorf("listen = %q, want %q", got, c.want)
			}
		})
	}
}

func TestListenHelpNamesThePlatformDefault(t *testing.T) {
	t.Run("windows", func(t *testing.T) {
		got := listenHelp("windows")
		if !strings.Contains(got, "default 127.0.0.1:7420") || strings.Contains(got, "default 0.0.0.0") {
			t.Errorf("help = %q, want the loopback default", got)
		}
	})
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			want := "default 0.0.0.0:7420, or 127.0.0.1:7420 with Tailscale mode on"
			if got := listenHelp(goos); !strings.Contains(got, want) {
				t.Errorf("help = %q, want %q", got, want)
			}
		})
	}
}

func TestPairingBaseFollowsWhereAdmiralListens(t *testing.T) {
	t.Setenv("ADMIRAL_LAN_IP", "192.0.2.7")
	cfg, err := config.Parse([]byte(`{"version":1,"fleets":{"w":{"name":"W","claude":{}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, goos, bound, want string }{
		{"windows default", "windows", "127.0.0.1:7420", "http://127.0.0.1:7420"},
		{"windows every address", "windows", "0.0.0.0:7420", "http://192.0.2.7:7420"},
		{"windows LAN address", "windows", "192.0.2.9:7420", "http://192.0.2.9:7420"},
		{"mac default", "darwin", "0.0.0.0:7420", "http://192.0.2.7:7420"},
		{"linux default", "linux", "0.0.0.0:7420", "http://192.0.2.7:7420"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := pairingBase(c.goos, "7420", func() string { return c.bound }, func() *config.Config { return cfg })
			if got != c.want {
				t.Errorf("pairing base = %q, want %q", got, c.want)
			}
		})
	}
}

type connected chan struct{}

func (connected) Routes(*http.ServeMux)      {}
func (c connected) Connected(*server.Client) { c <- struct{}{} }

// tailnetBrowser attaches a browser to hub over the tailnet; moveURL gives the URL it was told to move to, "" when none.
func tailnetBrowser(t *testing.T, hub *server.Hub) (moveURL func() string) {
	t.Helper()
	registered := make(connected, 1)
	srv := httptest.NewServer((&server.Server{Hub: hub, Modules: []server.Module{registered},
		Path: func(*http.Request) string { return "tailnet" }}).Handler())
	t.Cleanup(srv.Close)
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	<-registered
	return func() string {
		// A marker sent afterwards ends the read, so no move message is one that never came.
		hub.Broadcast(map[string]string{"type": "marker"})
		url := ""
		for {
			_, data, err := conn.Read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var msg struct{ Type, URL string }
			if err := json.Unmarshal(data, &msg); err != nil {
				t.Fatal(err)
			}
			switch msg.Type {
			case "move":
				url = msg.URL
			case "marker":
				return url
			}
		}
	}
}

func TestTurningTailscaleModeOffMovesOnlyWhereTheDefaultIsTheLAN(t *testing.T) {
	for _, c := range []struct {
		goos, wantHost string
		wantBinds      int32
		wantLANURL     bool
	}{
		{"windows", "127.0.0.1", 0, false},
		{"darwin", "0.0.0.0", 1, true},
		{"linux", "0.0.0.0", 1, true},
	} {
		t.Run(c.goos, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ln.Close() })
			_, port, _ := net.SplitHostPort(ln.Addr().String())
			t.Setenv("ADMIRAL_PORT", port)
			t.Setenv("ADMIRAL_LAN_IP", "192.0.2.7")

			dir := t.TempDir()
			body := `{"version":1,"fleets":{"w":{"name":"W","claude":{}}},"remote":{"tailscale":false}}`
			if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cfg.Close() })
			guard, err := auth.New(t.TempDir(), port)
			if err != nil {
				t.Fatal(err)
			}

			lis := serveRig(t, ln, "127.0.0.1:"+port)
			var binds atomic.Int32
			// Stands on loopback: a test never opens a port to the network.
			lis.bind = func(string) (net.Listener, error) {
				binds.Add(1)
				return net.Listen("tcp", "127.0.0.1:0")
			}

			hub := server.NewHub()
			moveURL := tailnetBrowser(t, hub)

			moveListener(c.goos, lis, cfg, hub, guard, port)

			want := ""
			if c.wantLANURL {
				want = "http://192.0.2.7:" + port
			}
			if got := moveURL(); got != want {
				t.Errorf("the browser was told to move to %q, want %q", got, want)
			}

			if got := binds.Load(); got != c.wantBinds {
				t.Errorf("binds = %d, want %d", got, c.wantBinds)
			}
			if want := net.JoinHostPort(c.wantHost, port); lis.Addr() != want {
				t.Errorf("Addr() = %q, want %q", lis.Addr(), want)
			}
		})
	}
}

const firewallRule = `New-NetFirewallRule -DisplayName "Admiral" -Direction Inbound -Protocol TCP -LocalPort 7499 -Profile Private -Action Allow`

func printsFirewallCommand(lines string) bool {
	for _, line := range strings.Split(lines, "\n") {
		if strings.TrimSpace(line) == firewallRule {
			return true
		}
	}
	return false
}

func TestStartupPrintsTheFirewallCommandForLANModeOnWindows(t *testing.T) {
	t.Setenv("ADMIRAL_LAN_IP", "192.0.2.7")
	for _, host := range []string{"0.0.0.0", "", "::", "192.0.2.7"} {
		t.Run("listening on "+host, func(t *testing.T) {
			got := otherDeviceLines("windows", net.JoinHostPort(host, "0"), "7499", false, tailscale.Report{})
			if !printsFirewallCommand(got) {
				t.Errorf("startup lines lack the firewall command for port 7499:\n%s", got)
			}
			if !strings.Contains(got, `to devices on Private networks until removed: Remove-NetFirewallRule -DisplayName "Admiral"`) {
				t.Errorf("startup lines don't say what the rule opens or how to remove it:\n%s", got)
			}
		})
	}
	t.Run("with Tailscale mode on too", func(t *testing.T) {
		got := otherDeviceLines("windows", "0.0.0.0:7499", "7499", true, tailscale.Report{URL: "https://pc.example.ts.net/"})
		if !printsFirewallCommand(got) || !strings.Contains(got, "https://pc.example.ts.net/") {
			t.Errorf("startup lines want the ts.net URL and the firewall command:\n%s", got)
		}
	})
}

func TestStartupPrintsTailscaleThenListenAdviceOnLoopbackOnWindows(t *testing.T) {
	got := otherDeviceLines("windows", "127.0.0.1:7499", "7499", false, tailscale.Report{})
	ts, listen := strings.Index(got, "Tailscale mode"), strings.Index(got, "--listen 0.0.0.0:7499")
	if !strings.Contains(got, "not reachable") || ts < 0 || listen < ts {
		t.Errorf("startup lines want not reachable, then Tailscale mode, then --listen:\n%s", got)
	}
}

func TestStartupPrintsNoFirewallCommandForTailscaleModeOnLoopback(t *testing.T) {
	got := otherDeviceLines("windows", "127.0.0.1:7499", "7499", true, tailscale.Report{URL: "https://pc.example.ts.net/"})
	if strings.Contains(got, "NetFirewallRule") {
		t.Errorf("startup lines name the firewall:\n%s", got)
	}
}

func TestStartupPrintsNoFirewallCommandWithoutLANModeOnWindows(t *testing.T) {
	t.Setenv("ADMIRAL_LAN_IP", "192.0.2.7")
	for _, c := range []struct{ goos, host string }{
		{"windows", "127.0.0.1"},
		{"windows", "::1"},
		{"windows", "localhost"},
		{"darwin", "0.0.0.0"},
		{"linux", "0.0.0.0"},
	} {
		t.Run(c.goos+" on "+c.host, func(t *testing.T) {
			got := otherDeviceLines(c.goos, net.JoinHostPort(c.host, "7499"), "7499", false, tailscale.Report{})
			if strings.Contains(got, "NetFirewallRule") {
				t.Errorf("startup lines name the firewall:\n%s", got)
			}
		})
	}
}

func TestStartupPrintsHowToPairOnOneAddressOnWindows(t *testing.T) {
	ready := tailscale.Report{URL: "https://pc.example.ts.net/"}
	for _, c := range []struct {
		name, host, url string
		tsMode          bool
		ts              tailscale.Report
	}{
		{"IPv4", "192.0.2.9", "http://192.0.2.9:7499/", false, tailscale.Report{}},
		{"IPv6", "2001:db8::9", "http://[2001:db8::9]:7499/", false, tailscale.Report{}},
		{"with Tailscale mode on", "192.0.2.9", ready.URL, true, ready},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := otherDeviceLines("windows", net.JoinHostPort(c.host, "7499"), "7499", c.tsMode, c.ts)
			if !strings.Contains(got, c.url) {
				t.Errorf("startup lines lack %q:\n%s", c.url, got)
			}
			if strings.Contains(got, "admiral pair") || !strings.Contains(got, "Pairing a device needs --listen 0.0.0.0:7499") {
				t.Errorf("startup lines want how to pair, not a command that can't reach this address:\n%s", got)
			}
		})
	}
}
