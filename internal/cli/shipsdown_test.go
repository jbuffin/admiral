// With the server down, a ship whose turn ended with nothing to answer reads standing_by.
package cli

import (
	"io"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestShipsFromTmuxShowsAPlainStopAsStandingBy(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := tmuxtest.Dir(t, "sd")
	spec := sessionhost.SessionSpec{Name: "dory", Dir: home, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "dory"}, {"fleet", "work"}, {"harness", "claude"}}}
	srv := sessionhost.NewServer(tmux, filepath.Join(home, "tmux.sock"))
	if err := srv.StartSession(spec); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{{"@admiral-state", "needs_you"}, {"@admiral-reason", "stop"}} {
		if out, err := exec.Command(tmux, "-S", filepath.Join(home, "tmux.sock"), "set-option", "-p", "-t", "=dory:", kv[0], kv[1]).CombinedOutput(); err != nil {
			t.Fatalf("set %s: %v\n%s", kv[0], err, out)
		}
	}

	got, err := shipsFromTmux(home, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != "standing_by" {
		t.Errorf("ships = %+v, want dory standing_by", got)
	}
}
