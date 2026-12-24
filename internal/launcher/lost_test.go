// A lost ship's launch record reserves its name.
package launcher

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

func TestPickNameSkipsALostShip(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("pickName asks tmux for its sessions")
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := t.TempDir()
	for i, n := range names {
		if i == 7 {
			continue
		}
		rec := moor.LaunchRecord{Record: moor.Record{Name: n, Session: Slug(n), Fleet: "work", Harness: "claude"}, LostAt: time.Now()}
		if err := moor.WriteLaunch(home, rec); err != nil {
			t.Fatal(err)
		}
	}
	l := &Launcher{Tmux: bin, Socket: filepath.Join(t.TempDir(), "tmux.sock"), Home: home}
	for range 20 {
		got, err := l.pickName()
		if err != nil {
			t.Fatal(err)
		}
		if got != names[7] {
			t.Fatalf("picked %q, want %q, the only name with no lost ship", got, names[7])
		}
	}
}
