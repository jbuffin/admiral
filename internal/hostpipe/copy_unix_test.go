//go:build !windows

package hostpipe

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAHostFolderThatWasThereIsClosedToOthers(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "host")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testexe.ChmodDir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, build(t, "one"), "v1"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder is %v (%v), want it its owner's alone", info.Mode(), err)
	}
}
