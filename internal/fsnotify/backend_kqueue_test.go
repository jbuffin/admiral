//go:build freebsd || openbsd || netbsd || dragonfly || darwin

package fsnotify

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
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

// The inbox adds a session directory while the reader is still renewing the internal watch its parent gave it.
func TestAnAddDuringASubdirectoryRenewalStillHearsWritesInIt(t *testing.T) {
	t.Parallel()
	w, k := newKqueueWatcher(t)
	parent := t.TempDir()
	sub := filepath.Join(parent, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(parent); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(sub)
	if err != nil {
		t.Fatal(err)
	}

	added := make(chan error, 1)
	var once sync.Once
	k.afterReadFlags = func(path string) {
		if path != sub {
			return
		}
		once.Do(func() {
			// A free lock means nothing stops the Add from finishing here, between the read and the register.
			free := k.updates.TryLock()
			if free {
				k.updates.Unlock()
			}
			done := make(chan struct{})
			go func() { added <- w.Add(sub); close(done) }()
			if free {
				<-done
			}
		})
	}
	if err := k.sendCreateIfNew(sub, fi); err != nil {
		t.Fatal(err)
	}
	if err := <-added; err != nil {
		t.Fatal(err)
	}

	wantHeard(t, w, sub, parent)
}

// The reader can be handling an old watch's removal after the caller has already watched the path again.
func TestARemovalEventLeavesTheWatchNowOnThePathInPlace(t *testing.T) {
	t.Parallel()
	w, k := newKqueueWatcher(t)
	dir := t.TempDir()
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := w.Add(other); err != nil {
		t.Fatal(err)
	}

	k.forgetGone(dir)

	wantHeard(t, w, dir, other)
}

// A session directory can be replaced and added again before the reader has heard the old one was removed.
func TestAnAddOfAReplacedDirectoryWatchesTheOneNowThere(t *testing.T) {
	t.Parallel()
	w, _ := newKqueueWatcher(t)
	parent, other := t.TempDir(), t.TempDir()
	sub := filepath.Join(parent, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{parent, other} {
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
	}
	first := filepath.Join(parent, "a1")
	for _, p := range []string{first, filepath.Join(parent, "a2")} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Reading only the first event leaves the reader blocked on the next, short of anything queued for sub.
	for ev := range w.Events {
		if ev.Name == first {
			break
		}
	}
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(sub); err != nil {
		t.Fatal(err)
	}

	wantHeard(t, w, sub, other)
}

func newKqueueWatcher(t *testing.T) (*Watcher, *kqueue) {
	t.Helper()
	w, err := NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w, w.b.(*kqueue)
}

// wantHeard fails unless a file written in dir is reported. The kernel queues events in order, so a later file in
// the watched directory after bounds the wait without a clock.
func wantHeard(t *testing.T, w *Watcher, dir, after string) {
	t.Helper()
	written, later := filepath.Join(dir, "written"), filepath.Join(after, "later")
	for _, p := range []string{written, later} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for {
		select {
		case ev := <-w.Events:
			if ev.Name == written {
				return
			}
			if ev.Name == later {
				t.Fatalf("the file written in %s was never reported", dir)
			}
		case err := <-w.Errors:
			t.Fatal(err)
		}
	}
}
