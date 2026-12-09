package uselive

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// memberServer starts a tmux server on its own short socket with one ship pane that has a statusline.
func memberServer(t *testing.T, tmux, ship string) sessionhost.Server {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ul")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "m.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	srv := sessionhost.NewServer(tmux, sock)
	err = srv.StartSession(sessionhost.SessionSpec{Name: ship, Dir: dir, Argv: []string{"sleep", "600"}, Anchor: true,
		PaneOptions: [][2]string{{"statusline", `{"session_id":"` + ship + `"}`}, {"harness", "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func shipsOf(panes []Pane) []string {
	var out []string
	for _, p := range panes {
		out = append(out, p.Ship)
	}
	slices.Sort(out)
	return out
}

func TestEveryMembersPanesAreMergedAndOneMembersErrorDropsOnlyItsOwn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	station, fleet := memberServer(t, tmux, "st-ship"), memberServer(t, tmux, "fleet-ship")
	// A server whose tmux binary can't run fails its read.
	broken := sessionhost.NewServer(filepath.Join(t.TempDir(), "no-tmux"), "/tmp/none.sock")
	members := []sessionhost.Server{station, fleet}
	tm := &Tmux{Servers: func() []sessionhost.Server { return members }, Harness: func(string) string { return "claude" }}

	tm.refresh(context.Background())
	got, err := tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Fatalf("panes = %v, %v; want both members' ships", shipsOf(got), err)
	}

	members = []sessionhost.Server{station, broken, fleet}
	tm.refresh(context.Background())
	got, err = tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Errorf("with one member broken: panes = %v, %v; want the others' kept and no error", shipsOf(got), err)
	}
}
