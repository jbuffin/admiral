package outcomes

// Flush is how a reader of the log learns that the records it queued are in the file.

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// gatedWriter is a writer whose every write waits for a send on gate, before its line reaches the file.
// Closing gate, which the test's end does first, lets every write through.
func gatedWriter(t *testing.T) (w *Writer, path string, gate chan struct{}, open func()) {
	t.Helper()
	dir := t.TempDir()
	w = New(dir, (&logSink{}).logf)
	t.Cleanup(w.Close)
	gate = make(chan struct{})
	open = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(open)
	clock := fixedClock("2026-01-15T10:00:00Z")
	w.Now = func() time.Time { <-gate; return clock() }
	return w, filepath.Join(dir, "2026-01.jsonl"), gate, open
}

// flushing calls Flush on its own goroutine and closes the channel when it returns.
func flushing(w *Writer) <-chan struct{} {
	done := make(chan struct{})
	go func() { w.Flush(); close(done) }()
	return done
}

func returned(done <-chan struct{}) bool {
	synctest.Wait()
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func TestWriterFlushWaitsForTheWriteInFlightAndNotForLaterRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, path, gate, _ := gatedWriter(t)
		ran := false
		w.Enqueue(Record{Ship: "before", Event: "dismissed"}, func(error) { ran = true })
		synctest.Wait() // the writer has taken the record off the queue and is inside its write
		done := flushing(w)
		if returned(done) {
			t.Fatal("Flush returned while a record queued before it was still being written")
		}

		w.Enqueue(Record{Ship: "after", Event: "dismissed"}, nil)
		gate <- struct{}{} // writes "before"; "after" stays held
		if !returned(done) {
			t.Fatal("Flush waited for a record queued after it was called")
		}
		if got := readLines(t, path); len(got) != 1 || got[0]["ship"] != "before" {
			t.Errorf("file holds %v, want only the record queued before Flush", got)
		}
		if !ran {
			t.Error("Flush returned before the record's onDone had run")
		}
	})
}

// A full queue is where a flush that queues itself as Enqueue does would be dropped.
func TestWriterFlushOnAFullQueueWaitsForEveryRecordWithoutBlockingEnqueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, path, _, open := gatedWriter(t)
		w.Enqueue(Record{Ship: "held", Event: "dismissed"}, nil)
		synctest.Wait()
		for i := 0; i < 1024; i++ {
			w.Enqueue(Record{Ship: fmt.Sprintf("q%d", i), Event: "dismissed"}, nil)
		}
		done := flushing(w)
		if returned(done) {
			t.Fatal("Flush returned with 1025 records unwritten")
		}
		w.Enqueue(Record{Ship: "overflow", Event: "dismissed"}, nil) // dropped; it must not block

		open()
		<-done
		got := readLines(t, path)
		if len(got) != 1025 || got[0]["ship"] != "held" || got[1024]["ship"] != "q1023" {
			t.Errorf("after Flush the file holds %d lines, want the held record and all 1024 queued, in order", len(got))
		}
	})
}

func TestWriterFlushReturnsWhenThereIsNothingToWaitFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New(t.TempDir(), (&logSink{}).logf)
		t.Cleanup(w.Close)
		w.Flush()
		w.Close()
		w.Flush()
	})
}
