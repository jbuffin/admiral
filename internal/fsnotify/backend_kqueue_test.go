//go:build freebsd || openbsd || netbsd || dragonfly || darwin

package fsnotify

import "testing"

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
