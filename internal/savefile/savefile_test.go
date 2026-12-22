// What a save leaves on disk, on every platform.
package savefile_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// tickClock passes time without waiting for it.
type tickClock struct{ now time.Time }

func (c *tickClock) Now() time.Time        { return c.now }
func (c *tickClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

func save(t *testing.T, path, content string) {
	t.Helper()
	if err := savefile.Write(path, []byte(content), savefile.Options{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func plant(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want %q", filepath.Base(path), got, err, want)
	}
}

func holdsOnly(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("directory holds %q, want %q", got, want)
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestASaveCreatesTheFileThenReplacesItAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	for _, content := range []string{"first", "second"} {
		if err := savefile.Write(path, []byte(content), savefile.Options{Sync: true}); err != nil {
			t.Fatalf("Write: %v", err)
		}
		holds(t, path, content)
		holdsOnly(t, dir, "state.json")
	}
}

func TestAReaderOfTheOldFileKeepsItsBytesWhileASaveReplacesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	save(t, path, "old content")
	f, err := savefile.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()
	save(t, path, "new")
	if got, err := io.ReadAll(f); err != nil || string(got) != "old content" {
		t.Errorf("the reader that was open = %q, %v; want the old content", got, err)
	}
	if got, err := savefile.ReadFile(path); err != nil || string(got) != "new" {
		t.Errorf("ReadFile = %q, %v; want new", got, err)
	}
}

func TestAMissingFileReadsAsNotExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent")
	_, readErr := savefile.ReadFile(path)
	_, openErr := savefile.Open(path)
	for _, err := range []error{readErr, openErr} {
		// Callers use both, and os.IsNotExist sees only an *fs.PathError.
		if !errors.Is(err, fs.ErrNotExist) || !os.IsNotExist(err) {
			t.Errorf("err = %v, want not-exist", err)
		}
	}
}

func TestASaveIntoAMissingDirectoryFailsAndMakesNothing(t *testing.T) {
	dir := t.TempDir()
	err := savefile.Write(filepath.Join(dir, "no", "state.json"), []byte("x"), savefile.Options{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Write = %v, want not-exist", err)
	}
	holdsOnly(t, dir)
}

func TestAFailedSaveLeavesWhatWasThereAndNoTemp(t *testing.T) {
	dir := t.TempDir()
	save(t, filepath.Join(dir, "ok"), "x")
	full := filepath.Join(dir, "full")
	if err := os.Mkdir(full, 0o700); err != nil {
		t.Fatal(err)
	}
	plant(t, filepath.Join(full, "keep"), "kept")
	root := openRoot(t, dir)
	if err := savefile.Write(full, []byte("x"), savefile.Options{Clock: &tickClock{}}); err == nil {
		t.Error("Write over a directory succeeded")
	}
	if err := savefile.WriteIn(root, "full", []byte("x"), savefile.Options{Clock: &tickClock{}}); err == nil {
		t.Error("WriteIn over a directory succeeded")
	}
	holds(t, filepath.Join(full, "keep"), "kept")
	holdsOnly(t, dir, "full", "ok")
}

func TestARootedSaveReplacesTheFileInsideItsRoot(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	plant(t, filepath.Join(sub, "brief.md"), "old")
	if err := savefile.WriteIn(openRoot(t, dir), "sub/brief.md", []byte("new"), savefile.Options{}); err != nil {
		t.Fatalf("WriteIn: %v", err)
	}
	holds(t, filepath.Join(sub, "brief.md"), "new")
	holdsOnly(t, sub, "brief.md")
}

func TestARootedSaveNeverWritesOutsideItsRoot(t *testing.T) {
	outer := t.TempDir()
	inner := filepath.Join(outer, "inner")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	root := openRoot(t, inner)
	if err := savefile.WriteIn(root, "in", []byte("x"), savefile.Options{}); err != nil {
		t.Fatalf("WriteIn: %v", err)
	}
	if err := savefile.WriteIn(root, "../out", []byte("x"), savefile.Options{}); err == nil {
		t.Error("WriteIn of ../out succeeded")
	}
	holdsOnly(t, outer, "inner")
}

func TestRenameReplacesTheTarget(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)
	for _, c := range []struct {
		name   string
		rename func() error
	}{
		{"Rename", func() error {
			return savefile.Rename(filepath.Join(dir, "tmp"), filepath.Join(dir, "file"), &tickClock{})
		}},
		{"RenameIn", func() error { return savefile.RenameIn(root, "tmp", "file", &tickClock{}) }},
	} {
		plant(t, filepath.Join(dir, "file"), "old")
		plant(t, filepath.Join(dir, "tmp"), c.name)
		if err := c.rename(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		holds(t, filepath.Join(dir, "file"), c.name)
		holdsOnly(t, dir, "file")
		if err := c.rename(); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s of a missing source = %v, want not-exist", c.name, err)
		}
		holds(t, filepath.Join(dir, "file"), c.name)
	}
}
