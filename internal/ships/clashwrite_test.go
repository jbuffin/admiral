package ships

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAStateWriteOnANameTwoFleetsHoldIsRefusedAndWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	socks := []string{f.fleetSock("a"), f.fleetSock("b")}
	for _, sock := range socks {
		f.ship(t, sock, "twin")
		f.tmuxOn(t, sock, "set-option", "-p", "-t", "=twin:", "@admiral-state", "needs_you")
		f.tmuxOn(t, sock, "set-option", "-p", "-t", "=twin:", "@admiral-reason", "stop")
	}
	// Sync reads every server before it returns, so both rows are listed without a wait.
	if err := f.s.Host.Sync(f.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	n := 0
	for _, row := range f.s.sessions() {
		if row.Name == "twin" && row.IsShip() && row.State == "needs_you" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("twin rows needing you = %d, want 2", n)
	}

	_, err := f.s.InputSeen("twin")

	if err == nil || !strings.Contains(err.Error(), socks[0]) || !strings.Contains(err.Error(), socks[1]) {
		t.Errorf("InputSeen = %v, want a refusal naming both sockets", err)
	}
	for _, sock := range socks {
		if got := strings.TrimSpace(f.tmuxOn(t, sock, "show-options", "-pqv", "-t", "=twin:", "@admiral-state")); got != "needs_you" {
			t.Errorf("state on %s = %q, want it left needs_you", sock, got)
		}
	}
}

func TestEndingAShipWithNoRowKillsNothing(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	f.tmuxOn(t, f.stationSock, "new-session", "-d", "-s", "plain", "cat")

	err := f.s.killShip(context.Background(), "plain", false)

	if !errors.Is(err, ErrNotFound) {
		t.Errorf("killShip = %v, want ErrNotFound", err)
	}
	if !f.hasSession(f.stationSock, "plain") {
		t.Error("a session that is no ship was killed by its name")
	}
}

func TestEndingAShipNameTwoFleetsHoldIsRefused(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	socks := []string{f.fleetSock("a"), f.fleetSock("b")}
	for _, sock := range socks {
		f.ship(t, sock, "twin")
	}
	// Sync reads every server before it returns, so both rows are listed without a wait.
	if err := f.s.Host.Sync(f.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	err := f.s.killShip(context.Background(), "twin", false)

	if err == nil || !strings.Contains(err.Error(), socks[0]) || !strings.Contains(err.Error(), socks[1]) {
		t.Errorf("killShip = %v, want a refusal naming both sockets", err)
	}
	for _, sock := range socks {
		if !f.hasSession(sock, "twin") {
			t.Errorf("twin was killed on %s", sock)
		}
	}
}
