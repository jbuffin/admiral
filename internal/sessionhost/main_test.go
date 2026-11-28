package sessionhost

import (
	"os"
	"os/exec"
	"testing"
)

// Every Admiral tmux call passes -S; a missed one lands in this directory, never the engineer's default server.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("/tmp", "shd")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMUX_TMPDIR", dir)
	os.Unsetenv("TMUX")
	code := m.Run()
	_ = exec.Command("tmux", "kill-server").Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
