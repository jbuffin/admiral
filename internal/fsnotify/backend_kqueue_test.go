//go:build freebsd || openbsd || netbsd || dragonfly || darwin

package fsnotify

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The kernel hands a closed descriptor to the next open, so another goroutine's Add can hold the number before the removal is over.
func TestAWatchThatTakesARemovedWatchsDescriptorSurvivesTheRemoval(t *testing.T) {
	t.Parallel()
	w, err := NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	removed, added := t.TempDir(), t.TempDir()
	if err := w.Add(removed); err != nil {
		t.Fatal(err)
	}
	k := w.b.(*kqueue)
	k.afterClose = func(fd int) { k.watches.add(added, "", fd, true) }
	if err := w.Remove(removed); err != nil {
		t.Fatal(err)
	}
	if _, ok := k.watches.byPath(added); !ok {
		t.Error("the removal dropped the watch that took its descriptor, want it kept")
	}
}

// The reader watches a directory's children again on each change in it, while another goroutine may be adding one of them.
func TestAWatchAddedWhileItsParentIsReadAgainStillReportsWrites(t *testing.T) {
	t.Parallel()
	w, err := NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(parent); err != nil {
		t.Fatal(err)
	}
	k := w.b.(*kqueue)
	add := func() {
		if err := w.Add(child); err != nil {
			t.Error(err)
		}
	}
	added := false
	k.beforeRewatch = func() {
		if k.addMu.TryLock() { // nothing keeps another goroutine's Add out here
			k.addMu.Unlock()
			k.beforeRewatch = nil
			added = true
			add()
		}
	}
	fi, err := os.Lstat(child)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.sendCreateIfNew(child, fi); err != nil {
		t.Fatal(err)
	}
	if !added {
		add()
	}
	if info, _ := k.watches.byPath(child); info.dirFlags&unix.NOTE_WRITE == 0 {
		t.Error("the added watch no longer reports writes, want it kept")
	}
}
