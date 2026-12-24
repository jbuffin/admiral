// The no-replace rename that puts a clone in place.
package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameNoReplaceRefusesATakenNameAndLeavesBothAlone(t *testing.T) {
	root := t.TempDir()
	from := filepath.Join(root, "from")
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	file, dir := filepath.Join(root, "file"), filepath.Join(root, "dir")
	if err := os.WriteFile(file, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{file, dir} {
		if err := renameNoReplace(from, taken); !errors.Is(err, os.ErrExist) {
			t.Errorf("onto %s: %v, want os.ErrExist", filepath.Base(taken), err)
		}
		if _, err := os.Stat(from); err != nil {
			t.Fatalf("the source moved: %v", err)
		}
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "theirs" {
		t.Errorf("the taken file holds %q, %v", raw, err)
	}
	free := filepath.Join(root, "free")
	if err := renameNoReplace(from, free); err != nil {
		t.Fatalf("onto a free name: %v", err)
	}
	if _, err := os.Stat(free); err != nil {
		t.Error(err)
	}
}
