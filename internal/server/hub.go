package server

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const writeTimeout = 5 * time.Second

// Encoded is a message already in JSON, which a Client writes as it is.
type Encoded []byte

// Encode is json.Marshal without HTML escaping, so another station's text is not grown sixfold.
func Encode(v any) (Encoded, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// Modules push to a Client through Send and never see the WebSocket library.
type Client struct {
	id     int
	path   string // how the browser reached Admiral: "local", "lan", "tailnet" or ""
	bearer bool
	device string
	// station is the paired station on the other end; such a client is sent only what stationKeys names, what it opened and what the hub and SendStations send stations.
	station string
	// fleets is what a station's socket has open; replaced under mu, never changed in place.
	fleets atomic.Pointer[[]string]
	// versioned is whether the socket was opened on /ws/v1.
	versioned bool
	// following is set once the client has asked to follow push events.
	following atomic.Bool
	conn      *websocket.Conn
	ctx       context.Context

	mu   sync.Mutex
	sent map[string][]byte // last message each key delivered
	// told is the watching end a station was last sent; toldWatching is false until it was sent one. Both under mu.
	told         time.Time
	toldWatching bool

	// presence is the window's last report; it is the zero value until the window reports.
	presenceMu sync.Mutex
	visible    bool
	lastUsed   time.Time
}

func (c *Client) ID() int { return c.id }

// Path is how the browser reached Admiral: "local", "lan", "tailnet" or "" when unknown.
func (c *Client) Path() string { return c.path }

// Bearer is whether the socket authenticated with a bearer token.
func (c *Client) Bearer() bool { return c.bearer }

// Device is the paired device the socket came in under, empty when it has none.
func (c *Client) Device() string { return c.device }

// Station is the paired station on the other end, if that is what this client is.
func (c *Client) Station() (string, bool) { return c.station, c.station != "" }

// Versioned is whether the socket was opened on /ws/v1; the classic UI opens /ws.
func (c *Client) Versioned() bool { return c.versioned }

// Following is whether the client follows push events; it then gets no window broadcast of the count.
func (c *Client) Following() bool { return c.following.Load() }

func (c *Client) SetFollowing(on bool) { c.following.Store(on) }

// Close ends the connection; the client's read loop returns and the hub drops it.
func (c *Client) Close() { _ = c.conn.CloseNow() }

func (c *Client) Send(v any) error {
	if c.station != "" {
		return nil
	}
	return c.send(v)
}

// MaxOpenConversations is how many conversations a client holds open; one more closes the oldest.
// The relay and shipconv must cap alike, and it is here because the relay importing shipconv makes a cycle.
const MaxOpenConversations = 16

// SendConversation delivers a conversation message, which a station's socket takes too.
func (c *Client) SendConversation(v any) error {
	if c.station == "" {
		return c.send(v)
	}
	data, err := marshal(v)
	if err != nil {
		return err
	}
	// Checked here so nothing queued with the conversations later reaches a station unasked.
	var m map[string]json.RawMessage
	var typ string
	if json.Unmarshal(data, &m) != nil || json.Unmarshal(m["type"], &typ) != nil ||
		typ != "conversation" && typ != "conversation_opened" {
		return nil
	}
	return c.send(Encoded(data))
}

func (c *Client) send(v any) error {
	data, err := marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.write(data)
}

// marshal is json.Marshal, except that a message already Encoded is left as it is.
func marshal(v any) ([]byte, error) {
	if data, ok := v.(Encoded); ok {
		return data, nil
	}
	return json.Marshal(v)
}

// stationKeys is what a station is sent through SendOnce; each is built from this Admiral's own data, so none echoes back.
var stationKeys = []string{"ships", "inbox", "attention"}

// A message counts as delivered only when its write succeeds. build runs under
// the client's lock, so concurrent calls deliver the newest state last.
func (c *Client) SendOnce(key string, build func() any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.takes(key) {
		return nil
	}
	data, err := marshal(build())
	if err != nil {
		return err
	}
	if bytes.Equal(data, c.sent[key]) {
		return nil
	}
	if err := c.write(data); err != nil {
		return err
	}
	c.sent[key] = data
	return nil
}

func (c *Client) write(data []byte) error {
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, data)
}

type Hub struct {
	// Now is the clock for presence; tests replace it.
	Now func() time.Time

	mu      sync.Mutex
	next    int
	clients map[int]*Client
}

// WatchWindow is how long a window counts as watched after the person last used it.
const WatchWindow = 2 * time.Minute

// setPresence records a window's report: whether it is visible and how long ago it was last used.
func (c *Client) setPresence(visible bool, idle time.Duration, now time.Time) {
	c.presenceMu.Lock()
	c.visible, c.lastUsed = visible, now.Add(-idle)
	c.presenceMu.Unlock()
}

func (c *Client) watching(now time.Time) bool {
	c.presenceMu.Lock()
	defer c.presenceMu.Unlock()
	return c.visible && now.Sub(c.lastUsed) < WatchWindow
}

// Watching is whether any connected window is visible and was used within WatchWindow.
func (h *Hub) Watching() bool {
	now := h.Now()
	for _, c := range h.snapshot() {
		if c.watching(now) {
			return true
		}
	}
	return false
}

// watchedUntil is when this station's own windows stop counting as watched, zero when none does.
func (h *Hub) watchedUntil(now time.Time) time.Time {
	var until time.Time
	for _, c := range h.snapshot() {
		if !c.watching(now) {
			continue
		}
		c.presenceMu.Lock()
		if end := c.lastUsed.Add(WatchWindow); end.After(until) {
			until = end
		}
		c.presenceMu.Unlock()
	}
	return until
}

type watchingMessage struct {
	Type  string `json:"type"`
	ForMS int64  `json:"for_ms"`
}

// tellWatching sends a station how long this station's windows still count, if that end moved since it was last told.
// It reads the end under the client's lock, so concurrent calls deliver the newest one last.
func (h *Hub) tellWatching(c *Client) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := h.Now()
	until := h.watchedUntil(now)
	if c.toldWatching && until.Equal(c.told) {
		return
	}
	msg := watchingMessage{Type: "watching"}
	if !until.IsZero() {
		msg.ForMS = until.Sub(now).Milliseconds()
	}
	data, err := marshal(msg)
	if err != nil || c.write(data) != nil {
		return
	}
	c.told, c.toldWatching = until, true
}

// tellStations does not wait, so a slow station never holds up a window's reads.
func (h *Hub) tellStations() {
	for _, c := range h.snapshot() {
		if c.station != "" {
			go h.tellWatching(c)
		}
	}
}

// Stations is the paired stations that have a socket open to this one.
func (h *Hub) Stations() []string {
	var ids []string
	for _, c := range h.snapshot() {
		if c.station != "" && !slices.Contains(ids, c.station) {
			ids = append(ids, c.station)
		}
	}
	return ids
}

// SendStations delivers v to every paired station's socket and to no window.
func (h *Hub) SendStations(v any) {
	h.each(func(c *Client) {
		if c.station != "" {
			_ = c.send(v)
		}
	})
}

// SendWatching delivers v to the windows Watching counts and to no other client.
func (h *Hub) SendWatching(v any) {
	now := h.Now()
	h.each(func(c *Client) {
		if c.watching(now) {
			_ = c.Send(v)
		}
	})
}

func NewHub() *Hub { return &Hub{Now: time.Now, clients: map[int]*Client{}} }

func (h *Hub) add(ctx context.Context, conn *websocket.Conn, path string, bearer bool, device, station string, versioned bool) *Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	c := &Client{id: h.next, path: path, bearer: bearer, device: device, station: station, versioned: versioned, conn: conn, ctx: ctx, sent: map[string][]byte{}}
	h.clients[c.id] = c
	return c
}

func (h *Hub) remove(c *Client) {
	h.mu.Lock()
	delete(h.clients, c.id)
	h.mu.Unlock()
	if c.station == "" {
		h.tellStations()
	}
}

func (h *Hub) snapshot() []*Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*Client, 0, len(h.clients))
	for _, c := range h.clients {
		out = append(out, c)
	}
	return out
}

func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Windows is how many connected clients are not stations.
func (h *Hub) Windows() int {
	n := 0
	for _, c := range h.snapshot() {
		if c.station == "" {
			n++
		}
	}
	return n
}

func (h *Hub) SendTo(id int, v any) bool {
	h.mu.Lock()
	c := h.clients[id]
	h.mu.Unlock()
	if c == nil {
		return false
	}
	_ = c.Send(v)
	return true
}

func (h *Hub) Broadcast(v any) {
	h.each(func(c *Client) { _ = c.Send(v) })
}

func (h *Hub) BroadcastOnce(key string, build func() any) {
	h.each(func(c *Client) { _ = c.SendOnce(key, build) })
}

// BroadcastOnceEach is BroadcastOnce with each client built its own message.
func (h *Hub) BroadcastOnceEach(key string, build func(*Client) any) {
	h.each(func(c *Client) { _ = c.SendOnce(key, func() any { return build(c) }) })
}

// BroadcastOnceWindows is BroadcastOnce for the clients that do not follow push events, each built its own message.
func (h *Hub) BroadcastOnceWindows(key string, build func(*Client) any) {
	h.each(func(c *Client) {
		if !c.Following() {
			_ = c.SendOnce(key, func() any { return build(c) })
		}
	})
}

// Runs f for every client at once, so one slow client doesn't hold up the others.
func (h *Hub) each(f func(*Client)) {
	var wg sync.WaitGroup
	for _, c := range h.snapshot() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(c)
		}()
	}
	wg.Wait()
}

// SendPaths delivers v to every client that came in over one of the paths and returns when each write has
// finished or the bound has passed, whichever is first.
func (h *Hub) SendPaths(paths []string, v any, bound time.Duration) {
	var wg sync.WaitGroup
	for _, c := range h.snapshot() {
		if !slices.Contains(paths, c.path) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Send(v)
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(bound):
	}
}
