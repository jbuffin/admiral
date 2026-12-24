// The wake directory is refused as a junction, as it is as a symlink.
package moor

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsWakeStateRefusesAJunctionedDirectory(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "moored"), 0o700); err != nil {
		t.Fatal(err)
	}
	wake := filepath.Join(home, "moored", "wake")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", wake, elsewhere).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
	theirs := filepath.Join(elsewhere, "Nelson.json")
	if err := os.WriteFile(theirs, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadWake(home, "Nelson"); err == nil {
		t.Error("ReadWake followed the junction")
	}
	if err := WriteWake(home, "Nelson", sampleWake()); err == nil {
		t.Error("WriteWake followed the junction")
	}
	if err := RemoveWake(home, "Nelson"); err == nil {
		t.Error("RemoveWake followed the junction")
	}
	if b, err := os.ReadFile(theirs); err != nil || string(b) != "{}" {
		t.Errorf("the file behind the junction = %q, %v, want it untouched", b, err)
	}
}
