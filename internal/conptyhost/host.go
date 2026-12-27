// Package conptyhost is the admiral host process: the platform-neutral core behind the session host pipe.
package conptyhost

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// Host holds the sessions and their panes in memory and answers connections about them.
type Host struct {
	// after times the host's waits, so a test can hold and end them.
	after   func(time.Duration) <-chan time.Time
	now     func() time.Time
	version string
	home    string
	locator string // a pane's ADMIRAL_SESSION_HOST; empty leaves it as asked
	spawn   Spawner

	mu     sync.Mutex
	closed bool
	// ending is set once shutdown is agreed to: nothing starts after it.
	ending   bool
	asked    chan struct{}
	askOnce  sync.Once
	sessions map[string]*session
	lastPane int // never reused, so a killed pane's id stays missing
	peers    map[*peer]struct{}
	turns    turns
	starting map[string]string // the session of each pane whose program is still starting
	// wg counts the connections being served and the programs not yet reaped.
	wg sync.WaitGroup
}

// New is a host that answers hello with the Admiral version it runs; it has no way to start a pane.
func New(version string) *Host {
	return &Host{after: time.After, now: time.Now, version: version, sessions: map[string]*session{}, peers: map[*peer]struct{}{},
		turns: turns{}, starting: map[string]string{}, asked: make(chan struct{})}
}

// NewPlain is a host whose panes run their programs on plain pipes.
func NewPlain(version string) *Host {
	h := New(version)
	h.spawn = spawnPlain
	return h
}

// SetPipe names the pipe the host is served on, which each pane is told. Call it before serving.
func (h *Host) SetPipe(pipe string) { h.locator = sessionhost.PipeLocator(pipe) }

// Close hangs up every connection, ends every pane's program and waits for them.
func (h *Host) Close() {
	h.mu.Lock()
	h.closed = true
	for p := range h.peers {
		p.hangUp()
	}
	var panes []*pane
	for _, s := range h.sessions {
		panes = append(panes, s.panes...)
	}
	h.mu.Unlock()
	kill(panes)
	h.wg.Wait()
}

type helloReply struct {
	Op       string `json:"op"`
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	PID      int    `json:"pid"`
}

type errorReply struct {
	ID    *uint64         `json:"id,omitempty"`
	Error pipeproto.Error `json:"error"`
}

// ServeConn answers one connection until it closes or ctx ends, and closes it.
func (h *Host) ServeConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	p := newPeer(h, conn)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.peers[p] = struct{}{}
	h.wg.Add(1)
	h.mu.Unlock()
	defer h.wg.Done()
	defer context.AfterFunc(ctx, p.hangUp)()
	defer func() {
		p.dropTyping()
		p.hangUp()
		p.running.Wait()
		// A caller that left without reading the answer still asked.
		if p.leaving {
			h.askShutdown()
		}
		h.mu.Lock()
		delete(h.peers, p)
		h.mu.Unlock()
	}()
	if !h.greet(conn) {
		return
	}
	p.running.Add(1)
	go p.write()
	for fresh := true; ; fresh = false {
		msg, err := pipeproto.ReadMessage(conn)
		if err != nil {
			return
		}
		if op, id := head(msg); op == pipeproto.OpJoin && id != nil {
			var pane string
			_ = json.Unmarshal(msg["pane"], &pane)
			if !fresh {
				p.reply(refusal(id, pipeproto.CodeBadRequest, "join needs a connection of its own"))
			} else if p.serveJoin(conn, *id, pane) {
				return
			}
			continue
		}
		p.handle(msg)
	}
}

// greet answers the hello that must come first; it is written before anything else can be, so it goes straight out.
func (h *Host) greet(conn net.Conn) bool {
	msg, err := pipeproto.ReadMessage(conn)
	if err != nil {
		return false
	}
	op, id := head(msg)
	var reply any = helloReply{pipeproto.OpHello, pipeproto.Protocol, h.version, os.Getpid()}
	if op != pipeproto.OpHello {
		reply = refusal(id, pipeproto.CodeBadRequest, "say hello first")
	}
	body, err := json.Marshal(reply)
	if err != nil || pipeproto.WriteFrame(conn, pipeproto.KindJSON, body) != nil {
		return false
	}
	return op == pipeproto.OpHello
}

// head reads op and id from the message map; id is nil unless it is a number.
func head(msg map[string]json.RawMessage) (op string, id *uint64) {
	_ = json.Unmarshal(msg["op"], &op)
	// A type error leaves id pointing at 0.
	if json.Unmarshal(msg["id"], &id) != nil {
		id = nil
	}
	return op, id
}

func refusal(id *uint64, code, message string) errorReply {
	return errorReply{ID: id, Error: pipeproto.Error{Code: code, Message: message}}
}

// SetHome sets the absolute home every pane is told. Call it before the host serves a connection.
func (h *Host) SetHome(dir string) { h.home = dir }
