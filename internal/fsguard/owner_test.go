package fsguard_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/fsguard"
)

func TestWhatThisUserCreatedIsOwnedByTheCurrentUser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows fixtures set the owner first")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, file} {
		if !fsguard.OwnedByCurrentUser(path) {
			t.Errorf("OwnedByCurrentUser(%s) = false for something this user just made", path)
		}
	}
	if fsguard.OwnedByCurrentUser(filepath.Join(dir, "missing")) {
		t.Error("OwnedByCurrentUser = true for a path that is not there")
	}
	// The root directory is root's on every Unix.
	if os.Getuid() != 0 && fsguard.OwnedByCurrentUser("/") {
		t.Error("OwnedByCurrentUser = true for /, which is root's")
	}
}
