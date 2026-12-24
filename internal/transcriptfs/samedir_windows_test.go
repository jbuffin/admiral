// A junction and the folder it points to are the same directory.
package transcriptfs_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/transcriptfs"
)

func TestWindowsSameDirSeesThroughAJunction(t *testing.T) {
	dir, through := t.TempDir(), filepath.Join(t.TempDir(), "j")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", through, dir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
	if !transcriptfs.SameDir(dir, through) {
		t.Error("SameDir(folder, junction to it) = false, want true")
	}
}
