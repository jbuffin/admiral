// A save against the handles Windows lets another program hold on the file.
package savefile_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/savefile"
)

// hookClock runs a hook at each wait, so a test frees the file at a known attempt.
type hookClock struct {
	t      *testing.T
	now    time.Time
	sleeps int
	onWait func(int)
}

func (c *hookClock) Now() time.Time { return c.now }

func (c *hookClock) Sleep(d time.Duration) {
	c.now = c.now.Add(d)
	c.sleeps++
	if c.sleeps > 10_000 {
		c.t.Fatal("the save never gives up")
	}
	if c.onWait != nil {
		c.onWait(c.sleeps)
	}
}

// shareDelete opens path as a program that lets others replace it.
func shareDelete(t *testing.T, path string) *os.File {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(h), path)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// plainOpen is os.Open, which does not share delete and so blocks a replace.
func plainOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

var savers = map[string]func(dir string, clk savefile.Clock) error{
	"Write": func(dir string, clk savefile.Clock) error {
		return savefile.Write(filepath.Join(dir, "state.json"), []byte("new"), savefile.Options{Clock: clk})
	},
	"WriteIn": func(dir string, clk savefile.Clock) error {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		return savefile.WriteIn(root, "state.json", []byte("new"), savefile.Options{Clock: clk})
	},
}

func TestASaveReplacesAFileHeldOpenWithShareDeleteAtOnce(t *testing.T) {
	openers := map[string]func(*testing.T, string) *os.File{
		"share-delete": shareDelete,
		"savefile.Open": func(t *testing.T, path string) *os.File {
			f, err := savefile.Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { _ = f.Close() })
			return f
		},
	}
	for saver, write := range savers {
		for opener, open := range openers {
			t.Run(saver+" over "+opener, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "state.json")
				plant(t, path, "old")
				held := open(t, path)
				clk := &hookClock{t: t}
				if err := write(dir, clk); err != nil {
					t.Fatalf("save: %v", err)
				}
				if clk.sleeps != 0 {
					t.Errorf("waited %d times for a handle that shares delete", clk.sleeps)
				}
				if got, err := io.ReadAll(held); err != nil || string(got) != "old" {
					t.Errorf("the held handle = %q, %v; want old", got, err)
				}
				holds(t, path, "new")
			})
		}
	}
}

func TestASaveRetriesAndSucceedsOnceTheHandleThatDoesNotShareCloses(t *testing.T) {
	for saver, write := range savers {
		t.Run(saver, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			plant(t, path, "old")
			held := plainOpen(t, path)
			clk := &hookClock{t: t}
			clk.onWait = func(n int) {
				if n != 3 {
					return
				}
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 2 {
					t.Errorf("during the save the directory holds %v, %v; want the file and one temp", entries, err)
				}
				for _, e := range entries {
					// Crew directories are read while they are saved into, and skip dot names.
					if e.Name() != "state.json" && saver == "Write" && !strings.HasPrefix(e.Name(), ".") {
						t.Errorf("temp file %q has no leading dot", e.Name())
					}
				}
				_ = held.Close()
			}
			if err := write(dir, clk); err != nil {
				t.Fatalf("save: %v", err)
			}
			if clk.sleeps != 3 {
				t.Errorf("waited %d times, want 3", clk.sleeps)
			}
			holds(t, path, "new")
			holdsOnly(t, dir, "state.json")
		})
	}
}

func TestASaveGivesUpOnAFileThatStaysHeldAndLeavesItAsItWas(t *testing.T) {
	for saver, write := range savers {
		t.Run(saver, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			plant(t, path, "old")
			plainOpen(t, path)
			clk := &hookClock{t: t}
			err := write(dir, clk)
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				t.Errorf("save = %v, want access denied or a sharing violation", err)
			}
			if waited := clk.now.Sub(time.Time{}); waited < 1500*time.Millisecond || waited > 3*time.Second {
				t.Errorf("gave up after %v, want about 2s", waited)
			}
			holds(t, path, "old")
			holdsOnly(t, dir, "state.json")
		})
	}
}

var renamers = map[string]func(dir string, clk savefile.Clock) error{
	"Rename": func(dir string, clk savefile.Clock) error {
		return savefile.Rename(filepath.Join(dir, "tmp"), filepath.Join(dir, "file"), clk)
	},
	"RenameIn": func(dir string, clk savefile.Clock) error {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		return savefile.RenameIn(root, "tmp", "file", clk)
	},
}

func TestARenameReplacesAFileHeldOpenWithShareDeleteAtOnce(t *testing.T) {
	for name, rename := range renamers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "file")
			plant(t, path, "old")
			plant(t, filepath.Join(dir, "tmp"), "new")
			shareDelete(t, path)
			clk := &hookClock{t: t}
			if err := rename(dir, clk); err != nil || clk.sleeps != 0 {
				t.Fatalf("%s = %v after %d waits, want success with none", name, err, clk.sleeps)
			}
			holds(t, path, "new")
		})
	}
}

func TestARenameRetriesAndSucceedsOnceTheHandleThatDoesNotShareCloses(t *testing.T) {
	for name, rename := range renamers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "file")
			plant(t, path, "old")
			plant(t, filepath.Join(dir, "tmp"), "new")
			held := plainOpen(t, path)
			clk := &hookClock{t: t, onWait: func(n int) {
				if n == 3 {
					_ = held.Close()
				}
			}}
			if err := rename(dir, clk); err != nil || clk.sleeps != 3 {
				t.Fatalf("%s = %v after %d waits, want success after 3", name, err, clk.sleeps)
			}
			holds(t, path, "new")
			holdsOnly(t, dir, "file")
		})
	}
}

func TestASaveAndAReadWorkPastTheOldPathLimit(t *testing.T) {
	dir := t.TempDir()
	for range 5 {
		dir = filepath.Join(dir, strings.Repeat("d", 60))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	save(t, path, "old")
	save(t, path, "new")
	if got, err := savefile.ReadFile(path); err != nil || string(got) != "new" {
		t.Errorf("ReadFile = %q, %v; want new", got, err)
	}
}
