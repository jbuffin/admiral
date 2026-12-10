//go:build !unix

package tmuxtest

import (
	"os"
	"testing"
)

// Dir is a temporary directory; there is no tmux to clean up after on this platform.
func Dir(t testing.TB, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// Hold does nothing on this platform.
func Hold(dir string, pid int, argv0 string) error { return nil }
