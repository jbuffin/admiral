package conptyhost

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"syscall"
)

// What may wait for one pane's program, the call being written included.
const (
	queuedInputs     = 64
	queuedInputBytes = 4 << 20
)

// entry is one call's bytes, written whole.
type entry struct {
	data    []byte
	started bool
	done    chan struct{} // closed once written, or once the program has turned it away
	err     error         // why the program did not take it; read only after done
}

// inputQueue is what waits to be typed into one pane, in the order the host took it.
type inputQueue struct {
	mu      sync.Mutex
	entries []*entry
	bytes   int
	wake    chan struct{}
}

func newInputQueue() *inputQueue { return &inputQueue{wake: make(chan struct{}, 1)} }

// push is nil when the pane has no room left.
func (q *inputQueue) push(data []byte) *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.entries) >= queuedInputs || q.bytes+len(data) > queuedInputBytes {
		return nil
	}
	e := &entry{data: data, done: make(chan struct{})}
	q.entries = append(q.entries, e)
	q.bytes += len(data)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return e
}

// drop takes a call out unless its bytes have started.
func (q *inputQueue) drop(e *entry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !e.started {
		q.remove(e)
	}
}

func (q *inputQueue) remove(e *entry) {
	if i := slices.Index(q.entries, e); i >= 0 {
		q.entries = slices.Delete(q.entries, i, i+1)
		q.bytes -= len(e.data)
	}
}

func (q *inputQueue) next() *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.entries) == 0 {
		return nil
	}
	q.entries[0].started = true
	return q.entries[0]
}

// write is the one writer of a pane's program; it ends with the pane.
func (p *pane) write() {
	for {
		select {
		case <-p.done:
			return
		case <-p.input.wake:
		}
		for e := p.input.next(); e != nil; e = p.input.next() {
			// A program that has closed its input takes nothing, as a dead one does.
			if _, err := p.proc.Write(e.data); err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, os.ErrClosed) {
				e.err = fmt.Errorf("the pane did not take the input: %w", err)
			}
			p.input.mu.Lock()
			p.input.remove(e)
			p.input.mu.Unlock()
			close(e.done)
		}
	}
}
