package conptyhost

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
)

// What may wait for one pane's program, the call being written included. What the terminal
// itself answers has room of its own, so that it never takes the user's.
const (
	queuedInputs      = 64
	queuedInputBytes  = 4 << 20
	queuedAnswers     = 64
	queuedAnswerBytes = 64 << 10
)

// entry is one call's bytes, written whole.
type entry struct {
	data    []byte
	answer  bool
	started bool
	done    chan struct{} // closed once written, or once the program has turned it away
	err     error         // why the program did not take it; read only after done
}

// inputQueue is what waits to be typed into one pane, in the order the host took it.
type inputQueue struct {
	mu             sync.Mutex
	entries        []*entry
	users, answers room
	wake           chan struct{}
}

type room struct{ entries, bytes int }

func (q *inputQueue) room(answer bool) *room {
	if answer {
		return &q.answers
	}
	return &q.users
}

func newInputQueue() *inputQueue { return &inputQueue{wake: make(chan struct{}, 1)} }

// push is nil when the pane has no room left for the user.
func (q *inputQueue) push(data []byte) *entry {
	return q.add(data, false, queuedInputs, queuedInputBytes)
}

// pushAnswer drops an answer whole when the program has too many unread.
func (q *inputQueue) pushAnswer(data []byte) {
	q.add(data, true, queuedAnswers, queuedAnswerBytes)
}

func (q *inputQueue) add(data []byte, answer bool, entries, bytes int) *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	r := q.room(answer)
	if r.entries >= entries || r.bytes+len(data) > bytes {
		return nil
	}
	e := &entry{data: data, answer: answer, done: make(chan struct{})}
	q.entries = append(q.entries, e)
	r.entries++
	r.bytes += len(data)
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
		r := q.room(e.answer)
		r.entries--
		r.bytes -= len(e.data)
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
			if _, err := p.proc.Write(e.data); err != nil && !errors.Is(err, os.ErrClosed) {
				e.err = fmt.Errorf("the pane did not take the input: %w", err)
			}
			p.input.mu.Lock()
			p.input.remove(e)
			p.input.mu.Unlock()
			close(e.done)
		}
	}
}
