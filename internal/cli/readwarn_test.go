package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// unreadFleet is a home with a ship on the station and another on a fleet server that tmux cannot reach, made the
// process's own, so a test that uses it can't run in parallel.
func unreadFleet(t *testing.T) (fleet string) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "cw")
	if err != nil {
		t.Fatal(err)
	}
	station := filepath.Join(home, "tmux.sock")
	fleet = filepath.Join(home, "tmux", "a.sock")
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
	fake := tmuxtest.New(t, home)
	fake.Fail(fleet, "error connecting to "+fleet+" (Permission denied)")
	t.Setenv("PATH", filepath.Dir(fake.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADMIRAL_HOME", home)
	// The tests may run inside a ship, whose variables would speak for it.
	for _, name := range []string{"ADMIRAL_SHIP", "ADMIRAL_REPORT", "ADMIRAL_AUTOPILOT", launcher.ScoutEnv} {
		t.Setenv(name, "")
	}
	return fleet
}

func TestShipsWarnsOfAServerItCouldNotRead(t *testing.T) {
	fleet := unreadFleet(t)
	var out, errOut bytes.Buffer

	err := Ships([]string{"--port", "1"}, IO{Out: &out, Err: &errOut})

	if err != nil || !strings.Contains(out.String(), "legacy") {
		t.Fatalf("ships = %v, %q; want the station's ship still listed", err, out.String())
	}
	if !strings.Contains(errOut.String(), fleet) {
		t.Errorf("stderr = %q, want a warning naming %s", errOut.String(), fleet)
	}
}

func TestCrewWarnsOfAServerItCouldNotRead(t *testing.T) {
	fleet := unreadFleet(t)
	var out, errOut bytes.Buffer

	err := Crew([]string{"list", "--ship", "legacy"}, IO{Out: &out, Err: &errOut})

	if err != nil {
		t.Fatalf("crew list = %v, want the station ship's crew", err)
	}
	if !strings.Contains(errOut.String(), fleet) {
		t.Errorf("stderr = %q, want a warning naming %s", errOut.String(), fleet)
	}
}
