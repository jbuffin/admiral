package sessionhost

import (
	"fmt"
	"log"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// Host and Server calls pass -S and the hooks' bare tmux follows $TMUX, unset here; a stray call lands in this directory, never the engineer's server.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("/tmp", "shd")
	if err != nil {
		log.Fatal(err)
	}
	// A run killed before m.Run returns still has the stray server killed.
	leash, err := tmuxtest.NewLeash(dir)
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
	for _, s := range tmuxtest.Reap(dir) {
		fmt.Fprintln(os.Stderr, "a tmux server outlived its test and was killed:", s)
		code = 1
	}
	_ = os.RemoveAll(dir)
	leash.Release()
	os.Exit(code)
}
