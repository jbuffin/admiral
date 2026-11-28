package sessionhost

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Host and Server calls pass -S and the hooks' bare tmux follows $TMUX, unset here; a stray call lands in this directory, never the engineer's server.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("/tmp", "shd")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Setenv("TMUX_TMPDIR", dir); err != nil {
		log.Fatal(err)
	}
	if err := os.Unsetenv("TMUX"); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = exec.Command("tmux", "-S", filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default"), "kill-server").Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
