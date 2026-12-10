package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A browser joining a ship on a Fleet tmux server must be attached on that server's socket, not the station's.
func TestAttachingToAFleetShipUsesItsServersSocket(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "tmux")
	// A tmux that only records its arguments and fails, so the test needs no server.
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	const fleetSock = "/fleet/tmux/a.sock"
	var asked []string
	s := New(fake, "/station/tmux.sock", oneShip{})
	s.Resolve = func(ship string) (string, sessionhost.Server, *sessionhost.Host, error) {
		asked = append(asked, ship)
		return fleetSock, sessionhost.NewServer(fake, fleetSock), nil, nil
	}
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+srv.URL[len("http"):]+"/ws/bridge/ship", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"join","cols":80,"rows":24}`)); err != nil {
		t.Fatal(err)
	}
	_, _, _ = c.Read(ctx) // the attach fails, which closes the socket

	calls, _ := os.ReadFile(log)
	if len(asked) == 0 || asked[0] != "ship" {
		t.Errorf("the resolver was asked for %v, want it asked for the ship", asked)
	}
	if !strings.Contains(string(calls), "-S "+fleetSock) || strings.Contains(string(calls), "/station/tmux.sock") {
		t.Errorf("tmux was called with %q, want only the fleet socket %s", calls, fleetSock)
	}
}

// boatShip is oneShip with one crew boat whose pane is listed as pane.
type boatShip struct {
	oneShip
	pane string
}

func (b boatShip) Crew(string) ([]sessionhost.Crew, bool) {
	return []sessionhost.Crew{{Session: "ship", Name: "scout", PaneID: b.pane, WindowID: "@1"}}, true
}

// A name two servers hold must not send a boat's pane number to the other server's pane of that number.
func TestACrewBoatOfAnotherServerThanItsShipIsRefused(t *testing.T) {
	t.Parallel()
	const fleetSock = "/fleet/tmux/a.sock"
	s := New("/nonexistent/tmux", "/station/tmux.sock", boatShip{pane: "%1@/fleet/tmux/b.sock"})
	s.Resolve = func(string) (string, sessionhost.Server, *sessionhost.Host, error) {
		return fleetSock, sessionhost.NewServer("/nonexistent/tmux", fleetSock), nil, nil
	}
	mux := http.NewServeMux()
	s.Routes(mux)
	req := httptest.NewRequest(http.MethodGet, "/ws/bridge/ship/crew/scout", nil)
	rw := httptest.NewRecorder()

	mux.ServeHTTP(rw, req)

	if rw.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d for a boat on another server", rw.Code, http.StatusNotFound)
	}
}
