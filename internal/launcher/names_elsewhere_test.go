package launcher

// A ship's name is not one another station's ship already holds.

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPickNameSkipsANameAShipOnAnotherStationHolds(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := t.TempDir()
	held := map[string]bool{}
	for _, n := range names {
		held[Slug(n)] = n != names[7]
	}
	l := &Launcher{Tmux: tmux, Socket: filepath.Join(home, "tmux.sock"), Home: home,
		Elsewhere: func() map[string]bool { return held }}
	for range 20 {
		got, err := l.pickName()
		if err != nil {
			t.Fatal(err)
		}
		if got != names[7] {
			t.Fatalf("picked %q, want %q, the only name no other station holds", got, names[7])
		}
	}
}
