package inbox_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// heldLog is an outcome log stopped in a write with free places left in its queue. written lets it go and counts
// the records that aren't its own filler.
func heldLog(t *testing.T, s *inbox.Service, free int) (written func() int) {
	t.Helper()
	dir := t.TempDir()
	w := outcomes.New(dir, t.Logf)
	t.Cleanup(w.Close)
	s.Outcomes = w
	entered, release, open := make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-open:
		default:
			close(open)
		}
	})
	full := false
	hold := func() {
		w.Enqueue(outcomes.Record{Ship: "filler", Event: "filler"}, func(err error) {
			if errors.Is(err, outcomes.ErrDropped) {
				full = true // on the caller's goroutine
				return
			}
			select {
			case entered <- struct{}{}:
			case <-open:
				return
			}
			select {
			case <-release:
			case <-open:
			}
		})
	}
	hold()
	<-entered
	for !full {
		hold()
	}
	for range free {
		release <- struct{}{}
		<-entered
	}
	return func() (n int) {
		t.Helper()
		close(open)
		w.Flush()
		files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			n += bytes.Count(b, []byte("\n")) - bytes.Count(b, []byte(`"event":"filler"`))
		}
		return n
	}
}

func (r *planRig) threePlanned() planItem {
	r.t.Helper()
	r.propose(proposed("bosun", "", "Sign every page."), proposed("bosun", "", "Date every page."), proposed("bosun", "", "Number every page."))
	r.quiet()
	return r.open()
}

func TestAnAcceptAndItsUndoAreRecordedInFullWhenTheOutcomeLogIsBehind(t *testing.T) {
	r := newPlanRig(t)
	it := r.threePlanned()
	written := heldLog(t, r.s, 2)
	r.mustAccept(it.ID, map[string]any{it.CrewNotes.Scopes[0].ID: it.CrewNotes.Scopes[0].Plan}, nil)
	r.mustUndo(it.ID)
	if n := written(); n != 6 {
		t.Errorf("records written = %d, want 3 for the accept and 3 for the undo", n)
	}
}

func TestARemoveIsRecordedInFullWhenTheOutcomeLogIsBehind(t *testing.T) {
	r := newPlanRig(t)
	it := r.threePlanned()
	written := heldLog(t, r.s, 1)
	if code, body := r.postJSON("/api/inbox/_admiral/"+it.ID+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	if n := written(); n != 3 {
		t.Errorf("records written = %d, want one for each of the 3 proposals", n)
	}
}
