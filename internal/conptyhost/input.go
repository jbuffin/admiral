package conptyhost

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// What may wait for one pane's program, the call being written included. What the terminal
// itself answers has room of its own, so that it never takes the user's.
const (
	queuedInputs      = 64
	queuedInputBytes  = 4 << 20
	queuedAnswers     = 64
	queuedAnswerBytes = 64 << 10
)

// entry is one call's bytes, written whole but for a message's Enter, which follows a pause.
type entry struct {
	data   []byte
	answer bool
	// enter marks a pasted message, whose last byte is its Enter.
	enter   bool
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
func (q *inputQueue) push(data []byte, enter bool) *entry {
	return q.add(data, false, enter, queuedInputs, queuedInputBytes)
}

// pushAnswer drops an answer whole when the program has too many unread.
func (q *inputQueue) pushAnswer(data []byte) {
	q.add(data, true, false, queuedAnswers, queuedAnswerBytes)
}

func (q *inputQueue) add(data []byte, answer, enter bool, entries, bytes int) *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	r := q.room(answer)
	if r.entries >= entries || r.bytes+len(data) > bytes {
		return nil
	}
	e := &entry{data: data, answer: answer, enter: enter, done: make(chan struct{})}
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

// nextAnswer is the first answer waiting, wherever it is in the queue.
func (q *inputQueue) nextAnswer() *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.entries {
		if e.answer {
			e.started = true
			return e
		}
	}
	return nil
}

// write is the one writer of a pane's program; it ends with the pane.
func (p *pane) write(after func(time.Duration) <-chan time.Time) {
	for {
		select {
		case <-p.done:
			return
		case <-p.input.wake:
		}
		for e := p.input.next(); e != nil; e = p.input.next() {
			data := e.data
			if e.enter {
				data = data[:len(data)-1]
			}
			err := p.send(data)
			if e.enter && err == nil {
				err = p.pressEnter(after(enterWait), e.data[len(data):])
			}
			p.written(e, err)
		}
	}
}

// pressEnter writes a message's Enter once the pause is over. Only what the terminal itself says
// goes in between, so that a program waiting for an answer is not held.
func (p *pane) pressEnter(pause <-chan time.Time, key []byte) error {
	for {
		for a := p.input.nextAnswer(); a != nil; a = p.input.nextAnswer() {
			p.written(a, p.send(a.data))
		}
		select {
		case <-p.exited:
			return nil
		case <-p.input.wake:
		case <-pause:
			if p.hasExited() {
				return nil
			}
			return p.send(key)
		}
	}
}

func (p *pane) send(data []byte) error {
	_, err := p.proc.Write(data)
	return err
}

// written takes the entry out of the queue and lets its call be answered.
func (p *pane) written(e *entry, err error) {
	// A program that has closed its input takes nothing, as a dead one does.
	if err != nil && !errors.Is(err, os.ErrClosed) {
		e.err = fmt.Errorf("the pane did not take the input: %w", err)
	}
	p.input.mu.Lock()
	p.input.remove(e)
	p.input.mu.Unlock()
	close(e.done)
}
