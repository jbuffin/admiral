package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/tailscale"
)

// The LAN listener stands on loopback throughout: a test never opens a port to the network.
func TestTurningTailscaleModeOnSaysWhileTheLANStillReachesAdmiral(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no tailscale to run
	t.Setenv("ADMIRAL_PORT", "7499")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	lis := serveRig(t, ln, "0.0.0.0:7499")
	held := true
	lis.bind = func(addr string) (net.Listener, error) {
		if held && strings.HasPrefix(addr, "127.0.0.1:") {
			return nil, &net.OpError{Op: "listen", Net: "tcp", Addr: tcpAddr(addr), Err: syscall.EADDRINUSE}
		}
		return net.Listen("tcp", "127.0.0.1:0")
	}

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
	guard, err := auth.New(t.TempDir(), "7499")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&tailscale.Route{Config: cfg.Current, Port: "7499", Listening: lis.Listening}).Routes(mux)

	set := func(on bool) {
		t.Helper()
		if err := cfg.SetRemote(config.Remote{Tailscale: on}); err != nil {
			t.Fatal(err)
		}
	}
	move := func() { moveListener("darwin", lis, cfg, server.NewHub(), guard, "7499") }
	want := func(when string, lanOpen, failed bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/remote", nil))
		var view struct {
			LANOpen bool `json:"lanOpen"`
			Checks  []tailscale.Check
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		listenFailed := false
		for _, c := range view.Checks {
			listenFailed = listenFailed || c.ID == tailscale.CheckListen && !c.OK
		}
		if view.LANOpen != lanOpen || listenFailed != failed {
			t.Errorf("%s: lanOpen %v and failed listen check %v, want %v and %v", when, view.LANOpen, listenFailed, lanOpen, failed)
		}
	}

	want("mode off", false, false)
	set(true)
	want("saved, not moved yet", true, false)
	move()
	want("another app holds the port", true, true)
	if !errors.Is(lis.Err(), syscall.EADDRINUSE) {
		t.Errorf("Err() = %v, want the refused bind", lis.Err())
	}
	wantServed(t, lis.ln.Addr().String())

	held = false
	set(false)
	move()
	want("turned off after the failure", false, false)
	set(true)
	move()
	want("turned on again with the port free", false, false)
	if lis.Addr() != "127.0.0.1:7499" {
		t.Errorf("Addr() = %q, want loopback", lis.Addr())
	}
}
