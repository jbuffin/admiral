package relay

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	openType  = "conversation_open"
	closeType = "conversation_close"

	// What may wait for a station that is slow to read, before its socket is dropped and the held opens sent anew.
	maxPending = 4 * server.MaxOpenConversations
)

type conversationKey struct{ ship, crew string }

type upstreamMessage struct {
	Type string `json:"type"`
	Ship string `json:"ship"`
	Crew string `json:"crew,omitempty"`
}

// linkID is one browser socket and one station: a station caps what a socket holds open, so none is shared.
type linkID struct {
	browser *server.Client
	station string
}

// conversationLink carries one browser's conversations on one station over a socket of its own.
type conversationLink struct {
	linkID
	cancel context.CancelFunc
	wake   chan struct{}

	mu      sync.Mutex // taken after Relay.mu, never held over a write
	held    []conversationKey
	pending []upstreamMessage
	closing bool
	conn    *websocket.Conn    // nil while there is no socket
	dialled auth.PairedStation // the pairing conn was dialled with
}

// Messages serves conversation messages that name another station there, and all others with local.
func (r *Relay) Messages(local map[string]server.MessageHandler) map[string]server.MessageHandler {
	out := maps.Clone(local)
	for _, typ := range []string{openType, closeType} {
		here := local[typ]
		out[typ] = func(ctx context.Context, c *server.Client, raw json.RawMessage) {
			// Keys are matched exactly: a struct decode would let a later "Station" override "station".
			var m map[string]json.RawMessage
			if json.Unmarshal(raw, &m) != nil {
				return
			}
			var ship, crew, to string
			for name, into := range map[string]*string{"ship": &ship, "crew": &crew, "station": &to} {
				// Dropped, not passed on: a message that may name another station must never open a ship here.
				if v, ok := m[name]; ok && json.Unmarshal(v, into) != nil {
					return
				}
			}
			if to == "" || to == r.Self {
				if here != nil {
					here(ctx, c, raw)
				}
				return
			}
			if _, station := c.Station(); station || ship == "" {
				return
			}
			id, key := linkID{c, to}, conversationKey{ship, crew}
			if typ == openType {
				r.openThere(ctx, id, key)
			} else {
				r.closeThere(id, key)
			}
		}
	}
	return out
}

// openThere only records the open: it runs in the browser socket's read loop, which a station must never stall.
func (r *Relay) openThere(ctx context.Context, id linkID, key conversationKey) {
	if s, ok := r.paired(id.station); !ok || s.Token == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.links[id]
	if l == nil {
		// ctx ends with the browser socket, and the link with it.
		ctx, cancel := context.WithCancel(ctx)
		l = &conversationLink{linkID: id, cancel: cancel, wake: make(chan struct{}, 1)}
		if r.links == nil {
			r.links = map[linkID]*conversationLink{}
		}
		r.links[id] = l
		go r.carry(ctx, l)
	}
	l.open(key)
}

func (r *Relay) closeThere(id linkID, key conversationKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.links[id]; l != nil && l.close(key) {
		delete(r.links, id)
	}
}

func (l *conversationLink) open(key conversationKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// A repeat is sent too: the browser repeats an open until it is acked.
	if !slices.Contains(l.held, key) {
		l.held = append(l.held, key)
		if len(l.held) > server.MaxOpenConversations {
			l.queueLocked(closeType, l.held[0])
			l.held = l.held[1:]
		}
	}
	l.queueLocked(openType, key)
}

// close forgets key and reports whether that leaves nothing held, which ends the link.
func (l *conversationLink) close(key conversationKey) (last bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.Index(l.held, key)
	if i < 0 {
		return false
	}
	l.held = slices.Delete(l.held, i, i+1)
	last = len(l.held) == 0
	l.closing = last
	if last && l.conn == nil {
		l.cancel()
	}
	l.queueLocked(closeType, key)
	return last
}

// queueLocked drops the message while there is no socket: connect sends all that is held.
func (l *conversationLink) queueLocked(typ string, key conversationKey) {
	if l.conn == nil {
		return
	}
	if len(l.pending) == maxPending {
		conn := l.conn
		l.conn, l.pending = nil, nil
		// Closing waits on the other end, so never under the lock.
		go func() { _ = conn.CloseNow() }()
		return
	}
	l.pending = append(l.pending, upstreamMessage{typ, key.ship, key.crew})
	l.signal()
}

func (l *conversationLink) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// carry keeps a socket to the station while the link lasts, doubling the wait while it gives nothing.
func (r *Relay) carry(ctx context.Context, l *conversationLink) {
	defer r.endLink(l)
	wait := firstRetry
	for {
		// Checked before every dial: an unpaired station is never dialled again.
		station, ok := r.paired(l.station)
		if !ok || station.Token == "" || ctx.Err() != nil {
			return
		}
		if r.converse(ctx, l, station) {
			wait = firstRetry
		}
		if ctx.Err() != nil || l.finished() {
			return
		}
		// The pause was grown against the old pairing, so a new one is dialled at once.
		if s, ok := r.paired(l.station); ok && repaired(s, station) {
			wait = firstRetry
			continue
		}
		select {
		case <-r.after(wait):
		case <-ctx.Done():
			return
		}
		wait = min(2*wait, maxRetry)
	}
}

func (r *Relay) endLink(l *conversationLink) {
	l.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.links[l.linkID] == l {
		delete(r.links, l.linkID)
	}
}

func (l *conversationLink) finished() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closing
}

// converse runs one socket to its end; answered is whether the station sent anything for the browser on it.
func (r *Relay) converse(ctx context.Context, l *conversationLink, station auth.PairedStation) (answered bool) {
	conn, _, err := r.dialStation(ctx, station, "/ws/v1")
	if err != nil {
		return false
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxFromStation)
	l.connect(conn, station)
	defer l.disconnect()
	// A pairing that changed since the lookup was reconciled before this socket was held.
	if s, ok := r.paired(station.ID); !ok || repaired(s, station) {
		return false
	}

	ctx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	running.Go(func() { r.ping(ctx, conn) })
	running.Go(func() { l.write(ctx, conn) })
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return answered
		}
		if m, ok := l.forBrowser(data); ok {
			answered = true
			// A failed write ends the browser socket, and the link with it.
			_ = l.browser.Send(m)
		}
	}
}

func (l *conversationLink) connect(conn *websocket.Conn, station auth.PairedStation) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn, l.dialled, l.pending = conn, station, nil
	for _, key := range l.held {
		l.queueLocked(openType, key)
	}
}

func (l *conversationLink) disconnect() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn, l.pending = nil, nil
}

// write sends what is queued until ctx ends, and closes the socket once the last close has gone.
func (l *conversationLink) write(ctx context.Context, conn *websocket.Conn) {
	for {
		l.mu.Lock()
		batch, closing := l.pending, l.closing
		l.pending = nil
		l.mu.Unlock()
		for _, m := range batch {
			data, err := json.Marshal(m)
			if err == nil {
				writeCtx, cancel := context.WithTimeout(ctx, bridgeWriteTimeout)
				err = conn.Write(writeCtx, websocket.MessageText, data)
				cancel()
			}
			if err != nil {
				_ = conn.CloseNow()
				return
			}
		}
		if closing {
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		select {
		case <-l.wake:
		case <-ctx.Done():
			return
		}
	}
}

// forBrowser is the station's message marked with its ID, if it is about a conversation the browser holds there. Keys
// are matched exactly, since a struct decode would take "Ship" for "ship" while a browser reads only the latter.
func (l *conversationLink) forBrowser(data []byte) (server.Encoded, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return nil, false
	}
	text := func(name string) (string, bool) {
		var s *string
		if json.Unmarshal(m[name], &s) != nil || s == nil {
			return "", false
		}
		return *s, true
	}
	typ, _ := text("type")
	ship, ok := text("ship")
	if !ok || typ != "conversation" && typ != "conversation_opened" {
		return nil, false
	}
	key := conversationKey{ship: ship}
	if _, boat := m["crew"]; boat {
		if key.crew, ok = text("crew"); !ok {
			return nil, false
		}
	}
	l.mu.Lock()
	held := slices.Contains(l.held, key)
	l.mu.Unlock()
	if !held {
		return nil, false
	}
	id, err := json.Marshal(l.station)
	if err != nil {
		return nil, false
	}
	m["station"] = id
	out, err := server.Encode(m)
	return out, err == nil
}

// dropConversations ends the links of a station that is gone and the sockets of one whose pairing changed; mu is held.
func (r *Relay) dropConversations(paired map[string]auth.PairedStation) {
	for id, l := range r.links {
		s, ok := paired[id.station]
		if !ok {
			delete(r.links, id)
			l.cancel()
			continue
		}
		l.mu.Lock()
		if conn := l.conn; conn != nil && repaired(s, l.dialled) {
			// Closing waits on the other end, so never under the lock.
			go func() { _ = conn.CloseNow() }()
		}
		l.mu.Unlock()
	}
}

func (r *Relay) after(d time.Duration) <-chan time.Time {
	if r.After != nil {
		return r.After(d)
	}
	return time.After(d)
}
