package conptyhost

import (
	"encoding/json"
	"net"
	"slices"
	"sync"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

const (
	// joinBytes is the output one viewer may leave unread before its join is closed.
	joinBytes = 16 << 20
	// outputBytes is the most one output frame carries.
	outputBytes = 512 << 10
)

type queued struct {
	kind byte // pipeproto.KindJSON or pipeproto.KindOutput
	body []byte
	// owned: body is this join's own copy; until then other joins share its array.
	owned bool
}

// join is one viewer's stream. Queueing never waits, so a slow viewer cannot stall its pane.
type join struct {
	wake chan struct{}
	// lagged is closed once the viewer has fallen too far behind.
	lagged chan struct{}

	mu    sync.Mutex
	queue []queued
	bytes int
	// end is the event that closes the stream, once set.
	end []byte
}

// add queues one item, or gives the join up and says so.
func (j *join) add(kind byte, body []byte) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.end != nil {
		return true
	}
	if j.bytes+len(body) > joinBytes {
		j.queue, j.end = nil, closing(pipeproto.EventLagged)
		j.signal()
		close(j.lagged)
		return false
	}
	// Small chunks share a frame, so what joinBytes counts is what the queue holds.
	if last := len(j.queue) - 1; kind == pipeproto.KindOutput && last >= 0 && j.queue[last].kind == kind && len(j.queue[last].body)+len(body) <= outputBytes {
		tail := &j.queue[last]
		if !tail.owned {
			tail.body, tail.owned = slices.Clip(tail.body), true
		}
		tail.body = append(tail.body, body...)
	} else {
		j.queue = append(j.queue, queued{kind: kind, body: body})
	}
	j.bytes += len(body)
	j.signal()
	return true
}

func (j *join) output(data []byte) bool {
	for len(data) > 0 {
		n := min(len(data), outputBytes)
		if !j.add(pipeproto.KindOutput, data[:n]) {
			return false
		}
		data = data[n:]
	}
	return true
}

// finish ends the stream once what is queued has been sent.
func (j *join) finish(name string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.end == nil {
		j.end = closing(name)
		j.signal()
	}
}

func (j *join) signal() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (j *join) next() (item queued, last, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.queue) > 0 {
		item, j.queue = j.queue[0], j.queue[1:]
		j.bytes -= len(item.body)
		return item, false, true
	}
	if j.end != nil {
		return queued{kind: pipeproto.KindJSON, body: j.end}, true, true
	}
	return queued{}, false, false
}

func closing(name string) []byte {
	body, _ := json.Marshal(map[string]string{"event": name})
	return body
}

// giveUp hangs up on a viewer that has fallen behind and does not take even the end of its stream.
func (j *join) giveUp(p *peer, written <-chan struct{}) {
	select {
	case <-j.lagged:
	case <-written:
		return
	}
	select {
	case <-p.host.after(lagWait):
		p.hangUp()
	case <-written:
	}
}

// write sends head, which is never dropped, then the stream.
func (j *join) write(p *peer, head [][]byte) {
	defer p.hangUp()
	for _, body := range head {
		if p.send(body) != nil {
			return
		}
	}
	for {
		item, last, ok := j.next()
		if !ok {
			select {
			case <-j.wake:
				continue
			case <-p.gone:
				return
			}
		}
		var err error
		if item.kind == pipeproto.KindOutput {
			err = pipeproto.WriteOutput(p.conn, pipeproto.JoinStream, item.body)
		} else {
			err = p.send(item.body)
		}
		if err != nil || last {
			return
		}
	}
}

// serveJoin gives conn over to one pane's stream until the viewer closes it. It reports false if there is no such pane.
func (p *peer) serveJoin(conn net.Conn, id uint64, pane string) bool {
	h := p.host
	j := &join{wake: make(chan struct{}, 1), lagged: make(chan struct{})}
	reply, _ := json.Marshal(map[string]uint64{"id": id})

	// One lock over the snapshot and the registration, so the output starts where the snapshot ends.
	h.mu.Lock()
	_, target, err := h.find(pane)
	if err != nil {
		h.mu.Unlock()
		p.answer(id, none, err)
		return false
	}
	body, err := json.Marshal(target.snapshot())
	if err != nil {
		h.mu.Unlock()
		p.answer(id, none, err)
		return false
	}
	// A sequence cut off by the snapshot starts the output.
	j.output(target.term.PendingInput())
	target.joins[j] = struct{}{}
	target.watched()
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(target.joins, j)
		target.watched()
		h.mu.Unlock()
	}()
	written := make(chan struct{})
	p.running.Add(2)
	go func() {
		defer p.running.Done()
		defer close(written)
		j.write(p, [][]byte{reply, body})
	}()
	go func() {
		defer p.running.Done()
		j.giveUp(p, written)
	}()
	// Nothing more is asked of this connection; its end is how the viewer leaves.
	for {
		if _, _, err := pipeproto.ReadFrame(conn); err != nil {
			p.hangUp()
			return true
		}
	}
}
