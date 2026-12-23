//go:build !windows

// Modes, links and a write the filesystem refuses, as the Mac and Linux see them.
package savefile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestASaveGivesTheFileTheModeAskedFor(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)
	// 0o664 and 0o777 hold bits a umask would drop.
	for _, c := range []struct{ asked, want fs.FileMode }{{0, 0o600}, {0o664, 0o664}, {0o777, 0o777}, {0o400, 0o400}} {
		o := savefile.Options{Mode: c.asked}
		for name, write := range map[string]func() error{
			"path":   func() error { return savefile.Write(filepath.Join(dir, "path"), []byte("x"), o) },
			"rooted": func() error { return savefile.WriteIn(root, "rooted", []byte("x"), o) },
		} {
			if err := write(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != c.want {
				t.Errorf("%s asked %o: mode = %o, want %o", name, c.asked, info.Mode().Perm(), c.want)
			}
		}
	}
}

func TestASaveReplacesALinkAtItsPathAndNeverWritesThroughIt(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)
	for name, write := range map[string]func() error{
		"path":   func() error { return savefile.Write(filepath.Join(dir, "path"), []byte("new"), savefile.Options{}) },
		"rooted": func() error { return savefile.WriteIn(root, "rooted", []byte("new"), savefile.Options{}) },
	} {
		target := filepath.Join(dir, name+"-target")
		plant(t, target, "untouched")
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := write(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		} else if !info.Mode().IsRegular() {
			t.Errorf("%s is %v, want a regular file", name, info.Mode())
		}
		holds(t, filepath.Join(dir, name), "new")
		holds(t, target, "untouched")
	}
}

func TestASaveThatCannotWriteItsTempLeavesTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	save(t, path, "old")
	if err := testexe.ChmodDir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })
	// The file itself stays writable, so a save that writes in place would succeed.
	if err := savefile.Write(path, []byte("new"), savefile.Options{}); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Write = %v, want permission denied", err)
	}
	holds(t, path, "old")
}
