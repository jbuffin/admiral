package conptyhost

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

const (
	queuedReplies = 8
	// queuedEvents and queuedBytes bound what one subscriber may leave unread before it is lagged.
	queuedEvents = 256
	queuedBytes  = 8 << 20
	// queuedIDs bounds the calls that wait in the event stream.
	queuedIDs = 1024
	// partBytes leaves room for base64 and the part's own fields within a frame.
	partBytes = 700_000
)

// peer is one connection. One goroutine writes it, so frames never interleave and no pane waits on a slow reader.
type typing struct {
	queue    *inputQueue
	entry    *entry
	canceled chan struct{}
}

type peer struct {
	host    *Host
	conn    net.Conn
	replies chan []byte
	wake    chan struct{}
	gone    chan struct{}
	once    sync.Once
	running sync.WaitGroup
	// leaving is set once this connection's shutdown is agreed to; the read loop's alone.
	leaving bool

	// unanswered counts the calls with their own goroutine, so a peer that reads no answer cannot pile them up.
	unanswered atomic.Int32

	mu sync.Mutex
	// typing holds, per request, the input call that is still waiting.
	typing map[uint64]typing

	// Guarded by host.mu.
	subscribed bool
	events     []event
	size       int
	// resync asks the writer for a fresh snapshot, which stands for every change not queued.
	resync bool
	lagged bool
	// subscribes and synced are the calls answered just before and just after the next snapshot.
	subscribes, synced []uint64
}

// event is a queued change, or the sync call of id when body is nil.
type event struct {
	body []byte
	id   uint64
}

func newPeer(h *Host, conn net.Conn) *peer {
	return &peer{host: h, conn: conn, replies: make(chan []byte, queuedReplies), wake: make(chan struct{}, 1),
		gone: make(chan struct{}), typing: map[uint64]typing{}}
}

func (p *peer) hangUp() {
	p.once.Do(func() {
		close(p.gone)
		_ = p.conn.Close()
	})
}

func (p *peer) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// push queues a change for a subscriber, or gives up on the queue and asks for a snapshot; the caller holds host.mu.
func (p *peer) push(body []byte) {
	if !p.subscribed || p.resync {
		return
	}
	if len(p.events) >= queuedEvents || p.size+len(body) > queuedBytes {
		p.drop()
		p.resync, p.lagged = true, true
	} else {
		p.events = append(p.events, event{body: body})
		p.size += len(body)
	}
	p.signal()
}

// drop empties the queue and keeps its sync calls, which would otherwise never return; the caller holds host.mu.
func (p *peer) drop() {
	for _, e := range p.events {
		if e.body == nil {
			p.synced = append(p.synced, e.id)
		}
	}
	p.events, p.size = nil, 0
}

// subscribe asks for a snapshot, its reply ahead of it in the same queue; the caller holds host.mu.
func (p *peer) subscribe(id uint64) {
	if p.full() {
		return
	}
	p.drop()
	p.subscribes = append(p.subscribes, id)
	p.subscribed, p.resync = true, true
	p.signal()
}

// sync puts synced after every change caused so far; the caller holds host.mu.
func (p *peer) sync(id uint64) {
	switch {
	case p.full():
		return
	case p.resync:
		p.synced = append(p.synced, id)
	default:
		p.events = append(p.events, event{id: id})
	}
	p.signal()
}

// full hangs up on a peer that asks and never reads, whose ids would otherwise pile up.
func (p *peer) full() bool {
	if len(p.events)+len(p.subscribes)+len(p.synced) < queuedIDs {
		return false
	}
	p.hangUp()
	return true
}

func syncedBody(id uint64) []byte {
	body, _ := json.Marshal(map[string]any{"event": pipeproto.EventSynced, "id": id})
	return body
}

// next is the pushed messages to write now, none when there is nothing to send.
func (p *peer) next() [][]byte {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	if p.resync {
		var out [][]byte
		for _, id := range p.subscribes {
			body, _ := json.Marshal(map[string]uint64{"id": id})
			out = append(out, body)
		}
		if p.lagged {
			out = append(out, pushed(pipeproto.EventLagged))
		}
		out = append(out, p.host.snapshot()...)
		for _, id := range p.synced {
			out = append(out, syncedBody(id))
		}
		p.resync, p.lagged, p.subscribes, p.synced = false, false, nil, nil
		return out
	}
	if len(p.events) == 0 {
		return nil
	}
	e := p.events[0]
	p.events = p.events[1:]
	if e.body == nil {
		return [][]byte{syncedBody(e.id)}
	}
	p.size -= len(e.body)
	return [][]byte{e.body}
}

func (p *peer) write() {
	defer p.running.Done()
	defer p.hangUp()
	for {
		select {
		case body := <-p.replies:
			if !p.deliver(body) {
				return
			}
			continue
		case <-p.gone:
			return
		default:
		}
		if bodies := p.next(); bodies != nil {
			for _, body := range bodies {
				if p.send(body) != nil {
					return
				}
			}
			continue
		}
		select {
		case body := <-p.replies:
			if !p.deliver(body) {
				return
			}
		case <-p.wake:
		case <-p.gone:
			return
		}
	}
}

// deliver writes one queued reply; nil stands for a shutdown's answer being out.
func (p *peer) deliver(body []byte) bool {
	if body == nil {
		p.host.askShutdown()
		return true
	}
	return p.send(body) == nil
}

// send writes one message, in parts when it is over a frame; replies are never that big.
func (p *peer) send(body []byte) error {
	if len(body) <= pipeproto.MaxPayload {
		return pipeproto.WriteFrame(p.conn, pipeproto.KindJSON, body)
	}
	for len(body) > 0 {
		n := min(len(body), partBytes)
		part, err := json.Marshal(pipeproto.Part{Event: pipeproto.EventPart, Data: body[:n], Last: n == len(body)})
		if err != nil {
			return err
		}
		if err := pipeproto.WriteFrame(p.conn, pipeproto.KindJSON, part); err != nil {
			return err
		}
		body = body[n:]
	}
	return nil
}

// reply queues a reply, waiting while the peer has not read the earlier ones.
func (p *peer) reply(msg any) {
	body, err := json.Marshal(msg)
	if err != nil {
		p.hangUp()
		return
	}
	select {
	case p.replies <- body:
	case <-p.gone:
	}
}

func (p *peer) handle(msg map[string]json.RawMessage) {
	op, id := head(msg)
	switch {
	case op == pipeproto.OpCancel:
		// A notice about an earlier request, with no reply of its own.
		var request uint64
		if json.Unmarshal(msg["request"], &request) == nil {
			p.cancel(request)
		}
	case id == nil:
		p.reply(refusal(nil, pipeproto.CodeBadRequest, "a request needs a numeric id"))
	case op == "" || op == pipeproto.OpHello:
		p.reply(refusal(id, pipeproto.CodeBadRequest, "a request needs an operation, and hello comes once"))
	case op == pipeproto.OpShutdown:
		p.shutdown(*id, msg)
	case op == pipeproto.OpSubscribe:
		p.host.mu.Lock()
		p.subscribe(*id)
		p.host.mu.Unlock()
	case op == pipeproto.OpSync:
		p.host.mu.Lock()
		subscribed := p.subscribed
		if subscribed {
			p.sync(*id)
		}
		p.host.mu.Unlock()
		if !subscribed {
			p.reply(map[string]any{"id": *id})
		}
	default:
		p.run(*id, op, msg)
	}
}

func (p *peer) run(id uint64, op string, msg map[string]json.RawMessage) {
	handler, known := operations[op]
	if !known {
		// The name is the peer's and may be nearly a whole frame, so it is not echoed.
		p.reply(refusal(&id, pipeproto.CodeUnknownOp, "this host does not know the operation"))
		return
	}
	var req pipeproto.Request
	body, err := json.Marshal(msg)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		p.reply(refusal(&id, pipeproto.CodeBadRequest, "the request's fields cannot be read"))
		return
	}
	if handler.types != nil {
		p.typeInto(id, req.Pane, handler.types(&req), handler.enter)
		return
	}
	h := p.host
	h.mu.Lock()
	names := h.sessionsOf(&req)
	locked := func() (pipeproto.Reply, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return handler.do(h, &req)
	}
	switch {
	case handler.waits:
		// Not limited: ending a harness is how a pane that takes no input is freed. It takes no
		// turn either, so a kill does not wait out its grace.
		wait := h.ahead(names)
		h.mu.Unlock()
		p.apart(func() {
			wait()
			result, err := handler.do(h, &req)
			p.answer(id, result, err)
		})
	case handler.slow || h.busy(names):
		wait, done := h.line(names)
		h.mu.Unlock()
		p.apart(func() {
			wait()
			result, err := locked()
			// Before the answer, which waits on a peer that does not read.
			done()
			p.answer(id, result, err)
		})
	default:
		result, err := handler.do(h, &req)
		h.mu.Unlock()
		p.answer(id, result, err)
	}
}

// apart runs one call beside the read loop, and hangs up on a peer that has too many of them unanswered.
func (p *peer) apart(call func()) {
	if p.unanswered.Add(1) > queuedIDs {
		p.hangUp()
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		defer p.unanswered.Add(-1)
		call()
	}()
}

// typeInto puts an input call in its pane's queue on the read loop, so one connection's calls are typed in the order it made them.
func (p *peer) typeInto(id uint64, pane string, data []byte, enter bool) {
	p.host.mu.Lock()
	_, target, err := p.host.find(pane)
	p.host.mu.Unlock()
	if err != nil {
		p.answer(id, none, err)
		return
	}
	select {
	case <-target.done: // a dead pane takes what is typed at it and does nothing
		p.answer(id, none, nil)
		return
	default:
	}
	e := target.input.push(data, enter)
	if e == nil {
		p.reply(refusal(&id, pipeproto.CodeFailed, "too much input is already waiting on this pane"))
		return
	}
	canceled := make(chan struct{})
	p.mu.Lock()
	p.typing[id] = typing{target.input, e, canceled}
	p.mu.Unlock()
	p.apart(func() {
		var failed error
		select {
		case <-e.done:
			failed = e.err
		case <-target.done:
		case <-canceled:
		case <-p.gone:
			target.input.drop(e)
			return
		}
		p.mu.Lock()
		if p.typing[id].canceled == canceled {
			delete(p.typing, id)
		}
		p.mu.Unlock()
		p.answer(id, none, failed)
	})
}

// cancel gives up one call that waits to be typed; the request is still answered.
func (p *peer) cancel(id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if call, waiting := p.typing[id]; waiting {
		// Here, not in the call's goroutine: the next request must find its place free.
		call.queue.drop(call.entry)
		delete(p.typing, id)
		close(call.canceled)
	}
}

// dropTyping takes out every call a connection that went away left unstarted.
func (p *peer) dropTyping() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, call := range p.typing {
		call.queue.drop(call.entry)
	}
}

func (p *peer) answer(id uint64, result pipeproto.Reply, err error) {
	if err != nil {
		p.reply(failure(id, err))
		return
	}
	body, err := json.Marshal(struct {
		ID uint64 `json:"id"`
		pipeproto.Reply
	}{id, result})
	if err == nil && len(body) <= pipeproto.MaxPayload {
		p.reply(json.RawMessage(body))
		return
	}
	// The session list is the one answer that grows with what the host holds.
	if err == nil && result.Sessions != nil {
		for len(body) > 0 {
			n := min(len(body), partBytes)
			p.reply(pipeproto.Part{Event: pipeproto.EventPart, ID: &id, Data: body[:n], Last: n == len(body)})
			body = body[n:]
		}
		return
	}
	p.reply(refusal(&id, pipeproto.CodeLimit, "the reply is too large to send"))
}

// failure names the error by its code; the client puts the sentinel's words back.
func failure(id uint64, err error) errorReply {
	var limit *sessionhost.LimitError
	code, message := pipeproto.CodeFailed, err.Error()
	for sentinel, its := range map[error]string{
		sessionhost.ErrNoSession:     pipeproto.CodeNoSession,
		sessionhost.ErrPaneGone:      pipeproto.CodePaneGone,
		sessionhost.ErrPaneDead:      pipeproto.CodePaneDead,
		sessionhost.ErrSessionExists: pipeproto.CodeSessionExists,
	} {
		if errors.Is(err, sentinel) {
			code, message = its, strings.TrimPrefix(strings.TrimPrefix(message, sentinel.Error()), ": ")
		}
	}
	if errors.As(err, &limit) {
		code, message = pipeproto.CodeLimit, limit.Msg
	}
	return refusal(&id, code, strings.TrimPrefix(message, "sessionhost: "))
}
