// When every listed Inbox item counts as answered since a time.
package inbox_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

// answerAt writes an answer file for id in dir, dated at.
func answerAt(t *testing.T, dir, id string, at time.Time) {
	t.Helper()
	path := filepath.Join(dir, id+".answer.json")
	writeItem(t, dir, id+".answer.json", map[string]any{"version": 1, "id": id})
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
}

func TestAnsweredSinceIsTrueOnlyWhenEveryListedItemHasANewerAnswer(t *testing.T) {
	t.Parallel()
	// Past, so a link or a directory made now is newer than it and only its kind can refuse it.
	since := time.Now().Add(-time.Hour).Truncate(time.Second)
	newer, older := since.Add(time.Minute), since.Add(-time.Minute)
	for _, c := range []struct {
		name  string
		ids   []string
		plant func(t *testing.T, dir string)
		want  bool
	}{
		{"every id answered after", []string{"q-1", "q-2"}, func(t *testing.T, dir string) {
			answerAt(t, dir, "q-1", newer)
			answerAt(t, dir, "q-2", newer)
		}, true},
		{"answered a millisecond after", []string{"q-1"}, func(t *testing.T, dir string) {
			answerAt(t, dir, "q-1", since.Add(time.Millisecond))
		}, true},
		{"no list", nil, func(t *testing.T, dir string) { answerAt(t, dir, "q-1", newer) }, false},
		{"an empty list", []string{}, func(t *testing.T, dir string) { answerAt(t, dir, "q-1", newer) }, false},
		{"one of two unanswered", []string{"q-1", "q-2"}, func(t *testing.T, dir string) { answerAt(t, dir, "q-1", newer) }, false},
		{"one of two answered before", []string{"q-1", "q-2"}, func(t *testing.T, dir string) {
			answerAt(t, dir, "q-1", newer)
			answerAt(t, dir, "q-2", older)
		}, false},
		{"answered at the same time", []string{"q-1"}, func(t *testing.T, dir string) { answerAt(t, dir, "q-1", since) }, false},
		{"an invalid id with an answer file", []string{"q.1"}, func(t *testing.T, dir string) { answerAt(t, dir, "q.1", newer) }, false},
		{"an answer that is a link", []string{"q-1"}, func(t *testing.T, dir string) {
			elsewhere := t.TempDir()
			answerAt(t, elsewhere, "q-1", newer)
			link(t, filepath.Join(elsewhere, "q-1.answer.json"), filepath.Join(dir, "q-1.answer.json"))
		}, false},
		{"an answer that is a directory", []string{"q-1"}, func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, "q-1.answer.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a ship directory that is a link", []string{"q-1"}, func(t *testing.T, dir string) {
			elsewhere := t.TempDir()
			answerAt(t, elsewhere, "q-1", newer)
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			link(t, elsewhere, dir)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			c.plant(t, shipDir(t, home, "s1"))
			if got := inbox.AnsweredSince(home, "s1", c.ids, since); got != c.want {
				t.Errorf("AnsweredSince(%q) = %v, want %v", c.ids, got, c.want)
			}
		})
	}
}

func TestAnsweredSinceCountsAnItemRemovedFromTheInboxAsAnswered(t *testing.T) {
	s, home, _ := newInbox(t)
	dir := shipDir(t, home, "s1")
	since := time.Now().Add(-time.Hour)
	writeItem(t, dir, "q-1.json", question("q-1", "2026-10-22T10:00:00Z"))
	if _, err := s.RemoveItem("s1", "q-1"); err != nil {
		t.Fatalf("RemoveItem = %v", err)
	}
	if !inbox.AnsweredSince(home, "s1", []string{"q-1"}, since) {
		t.Error("AnsweredSince = false for an item removed from the Inbox, want true")
	}
}
