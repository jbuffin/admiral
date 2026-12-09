package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// With the server down the CLI reads tmux itself; a Fleet tmux server's ships must show beside the station's.
func TestShipSessionsReadsEveryFleetServerBesideTheStation(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "cs")
	if err != nil {
		t.Fatal(err)
	}
	station, fleet := filepath.Join(home, "tmux.sock"), filepath.Join(home, "tmux", "a.sock")
	t.Cleanup(func() {
		for _, sock := range []string{station, fleet} {
			_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		}
		_ = os.RemoveAll(home)
	})
	if err := os.MkdirAll(filepath.Dir(fleet), 0o700); err != nil {
		t.Fatal(err)
	}
	for sock, name := range map[string]string{station: "legacy", fleet: "alpha"} {
		spec := sessionhost.SessionSpec{Name: name, Dir: home, Argv: []string{"cat"}, Anchor: true,
			Options: [][2]string{{"name", name}, {"fleet", "work"}, {"harness", "claude"}}}
		if err := sessionhost.NewServer(tmux, sock).StartSession(spec); err != nil {
			t.Fatal(err)
		}
	}

	got, err := shipSessions(home)
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]string{}
	for _, s := range got {
		seen[s.Name] = s.Socket
	}
	if seen["legacy"] != station {
		t.Errorf("legacy = %q, want a row on the station socket %q", seen["legacy"], station)
	}
	if seen["alpha"] != fleet {
		t.Errorf("alpha = %q, want a row on the fleet socket %q; got %v", seen["alpha"], fleet, seen)
	}
}

func TestAttachRefusesAShipNameOnTwoTmuxServers(t *testing.T) {
	t.Parallel()
	rows := []sessionhost.Session{
		{Name: "twin", Socket: "/s/tmux.sock", Crew: []sessionhost.Crew{{Name: "scout"}}},
		{Name: "twin", Socket: "/s/a.sock"},
		{Name: "solo", Socket: "/s/a.sock"},
	}
	ok := func(string) error { return nil }

	for _, args := range [][]string{{"twin"}, {"twin", "scout"}} {
		_, _, err := attachShip(rows, args, ok)
		if err == nil || !strings.Contains(err.Error(), "/s/tmux.sock") || !strings.Contains(err.Error(), "/s/a.sock") {
			t.Errorf("attach %v error = %v, want a refusal naming both sockets", args, err)
		}
	}
	if ship, _, err := attachShip(rows, []string{"solo"}, ok); err != nil || ship.Socket != "/s/a.sock" {
		t.Errorf("attach solo = %v, %v; want the ship on /s/a.sock", ship, err)
	}
}
