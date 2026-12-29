// Package outcomes is the append-only history of ships.
package outcomes

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrDropped = errors.New("outcome log: the record was dropped")

const queueSize = 1024

type Record struct {
	Ship   string
	Event  string
	Fields map[string]any // the event's own fields, flattened into the line
	At     time.Time      // the line's time; zero is when it is written
}

type item struct {
	recs   []Record
	onDone func(err error)
}

type Writer struct {
	Now func() time.Time
	// OnFail, when set, sees every record whose write failed (the log itself says so once); the e2e build uses it.
	OnFail func(Record, error)

	dir  string
	logf func(format string, args ...any)

	mu     sync.Mutex // guards closed, the counts and the send on queue
	closed bool
	queue  chan item
	done   chan struct{}
	// Records accepted into the queue and records finished with; progress signals each finish.
	queued, written uint64
	progress        sync.Cond

	// Both are touched by the writer goroutine, and overflowing also by Enqueue.
	failing     bool // the last write failed, and said so
	overflowing bool // a drop has been logged since the queue last drained
	lateLogged  bool // a record that came after Close has been logged
}

func New(dir string, logf func(format string, args ...any)) *Writer {
	w := &Writer{Now: time.Now, dir: dir, logf: logf, queue: make(chan item, queueSize), done: make(chan struct{})}
	w.progress.L = &w.mu
	go w.run()
	return w
}

// Enqueue never blocks. onDone runs on the writer goroutine, or for a dropped
// record on the caller's, with ErrDropped.
func (w *Writer) Enqueue(r Record, onDone func(err error)) {
	w.enqueue([]Record{r}, onDone)
}

// EnqueueAll takes one place in the queue however many records there are, so a large answer can't overflow it.
func (w *Writer) EnqueueAll(recs []Record) {
	if len(recs) > 0 {
		w.enqueue(recs, nil)
	}
}

func (w *Writer) enqueue(recs []Record, onDone func(err error)) {
	w.mu.Lock()
	if w.closed {
		if !w.lateLogged {
			w.lateLogged = true
			w.logf("outcome log: a %s record for %s came after the log was closed and is dropped", recs[0].Event, recs[0].Ship)
		}
		w.mu.Unlock()
		drop(onDone)
		return
	}
	select {
	case w.queue <- item{recs, onDone}:
		w.queued++
		w.mu.Unlock()
	default:
		if !w.overflowing {
			w.overflowing = true
			w.logf("outcome log: the queue of %d records is full, dropping records until it drains", queueSize)
		}
		w.mu.Unlock()
		drop(onDone)
	}
}

func drop(onDone func(err error)) {
	if onDone != nil {
		onDone(ErrDropped)
	}
}

// Flush returns once every record queued before the call is written and its onDone has run.
// An onDone must not call it: the writer would wait on itself.
func (w *Writer) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for target := w.queued; w.written < target; {
		w.progress.Wait()
	}
}

func (w *Writer) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
	<-w.done
}

func (w *Writer) run() {
	defer close(w.done)
	for it := range w.queue {
		var err error
		for _, r := range it.recs {
			err = w.write(r)
		}
		if it.onDone != nil {
			it.onDone(err) // only a single record has one
		}
		w.mu.Lock()
		if len(w.queue) == 0 {
			w.overflowing = false
		}
		w.written++ // after the flag is cleared, so a flushed caller starts a new fill
		w.progress.Broadcast()
		w.mu.Unlock()
	}
}

// write opens the file each time, so a directory that was missing or unwritable
// is tried again by the next record.
func (w *Writer) write(r Record) error {
	err := w.append(r)
	if err != nil && w.OnFail != nil {
		w.OnFail(r, err)
	}
	switch {
	case err != nil && !w.failing:
		w.logf("outcome log: %v", err)
		w.failing = true
	case err == nil:
		w.failing = false
	}
	return err
}

// Logged says whether a line of at's month matches.
func (w *Writer) Logged(at time.Time, match func(line map[string]any) bool) bool {
	f, err := os.Open(filepath.Join(w.dir, at.UTC().Format("2006-01")+".jsonl"))
	if err != nil {
		return false
	}
	defer f.Close()
	br := bufio.NewReader(f)
	for {
		raw, err := ReadLine(br)
		var line map[string]any
		if json.Unmarshal(raw, &line) == nil && match(line) {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func (w *Writer) append(r Record) error {
	now := w.Now().UTC()
	if !r.At.IsZero() {
		now = r.At.UTC()
	}
	line := map[string]any{}
	for k, v := range r.Fields {
		line[k] = v
	}
	line["v"], line["ts"], line["ship"], line["event"] = 1, now.Format(time.RFC3339), r.Ship, r.Event
	b, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("a %s record for %s: %w", r.Event, r.Ship, err)
	}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(w.dir, now.Format("2006-01")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
