// A junction to a folder is the same repo as the folder.
package repokey_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/repokey"
)

func TestWindowsKeyOfAFolderReachedThroughAJunctionIsTheFoldersKey(t *testing.T) {
	dir, through := t.TempDir(), filepath.Join(t.TempDir(), "j")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", through, dir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
	if got, want := repokey.Key(through), repokey.Key(dir); got != want {
		t.Errorf("Key(junction) = %q, want %q", got, want)
	}
}
