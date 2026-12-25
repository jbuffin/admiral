package conptyhost

import (
	"encoding/json"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// ShutdownAsked closes once a shutdown has been agreed to and answered; whoever serves the host then calls Close.
func (h *Host) ShutdownAsked() <-chan struct{} { return h.asked }

func (h *Host) askShutdown() { h.askOnce.Do(func() { close(h.asked) }) }

// agreeToShutdown is false when the host has to stay. It is decided and recorded in one hold of the lock, so
// no start can come between.
func (h *Host) agreeToShutdown(onlyIfEmpty bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	// turns holds the starts and kills under way, which no session shows.
	if onlyIfEmpty && len(h.sessions)+len(h.starting)+len(h.turns) > 0 {
		return false
	}
	h.ending = true
	return true
}

// shutdown answers on the read loop, so that leaving is set before the connection can end.
func (p *peer) shutdown(id uint64, msg map[string]json.RawMessage) {
	var onlyIfEmpty bool
	if raw, given := msg["only_if_empty"]; given && json.Unmarshal(raw, &onlyIfEmpty) != nil {
		p.reply(refusal(&id, pipeproto.CodeBadRequest, "the request's fields cannot be read"))
		return
	}
	if !p.host.agreeToShutdown(onlyIfEmpty) {
		p.reply(refusal(&id, pipeproto.CodeNotEmpty, "the host has a session or is at work on one"))
		return
	}
	p.leaving = true
	p.answer(id, none, nil)
	// The writer reaches this once the answer is written.
	select {
	case p.replies <- nil:
	case <-p.gone:
	}
}
