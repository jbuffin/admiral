package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A crew boat is opened and closed on the server its ship runs on, found from its own pane or by --ship.
func TestCrewTargetOfAFleetShipIsOnItsOwnServer(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "cc")
	if err != nil {
		t.Fatal(err)
	}
	fleet := filepath.Join(home, "tmux", "a.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", fleet, "kill-server").Run()
		_ = os.RemoveAll(home)
	})
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":"/nonexistent/claude"}}}}`
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(fleet), 0o700); err != nil {
		t.Fatal(err)
	}
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: home, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"fleet", "work"}, {"harness", "claude"}}}
	if err := sessionhost.NewServer(tmux, fleet).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_REPORT", "")
	t.Setenv("ADMIRAL_AUTOPILOT", "")

	for name, c := range map[string]struct{ env, ship string }{"from the ship's own pane": {"alpha", ""}, "by --ship": {"", "alpha"}} {
		t.Setenv("ADMIRAL_SHIP", c.env)
		got, err := crewTarget(c.ship)
		if err != nil {
			t.Errorf("%s: crewTarget: %v", name, err)
			continue
		}
		if got.sock != fleet {
			t.Errorf("%s: the crew target's socket is %q, want the fleet server's %q", name, got.sock, fleet)
		}
		if got.l.Socket != fleet {
			t.Errorf("%s: the launcher's socket is %q, want the fleet server's %q, so the window opens there", name, got.l.Socket, fleet)
		}
	}
}
