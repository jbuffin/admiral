package sessionhost_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

// The Model tier of the conformance suite, against tmux.
func TestConformanceModelOnTmux(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		t.Helper()
		// A short home: macOS limits a socket path to 104 bytes.
		home, err := os.MkdirTemp("/tmp", "shc")
		if err != nil {
			t.Fatal(err)
		}
		sock := filepath.Join(home, "tmux.sock")
		kill := func() { _ = exec.Command("tmux", "-S", sock, "kill-server").Run() }
		t.Cleanup(func() {
			kill()
			_ = os.RemoveAll(home)
		})
		return conformance.Subject{Host: sessionhost.Start(home), Crash: kill}
	})
}
