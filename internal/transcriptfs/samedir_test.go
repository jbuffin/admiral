// Two spellings of one directory are the same directory.
package transcriptfs_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/transcriptfs"
)

func TestSameDirSeesThroughTheDataVolumeOnAMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the data volume is a Mac's")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := "/System/Volumes/Data" + dir
	if _, err := os.Stat(other); err != nil {
		t.Skip("no data volume spelling:", err)
	}
	if !transcriptfs.SameDir(dir, other) {
		t.Errorf("SameDir(%q, %q) = false, want true", dir, other)
	}
}
