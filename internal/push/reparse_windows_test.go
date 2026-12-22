// A junction left where the key belongs is an unreadable key, never a new one.
package push_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/push"
)

func TestWindowsADanglingJunctionAtTheKeyPathIsAnError(t *testing.T) {
	home := t.TempDir()
	if _, err := push.LoadKey(home); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 1 {
		t.Fatalf("home = %v, %v, want only the key file", entries, err)
	}
	key, target := filepath.Join(home, entries[0].Name()), filepath.Join(t.TempDir(), "gone")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", key, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, err := push.LoadKey(home); err == nil {
		t.Error("LoadKey made a key over a junction")
	}
}
