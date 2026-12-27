package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
)

// ServerReader builds a conversation from the events a Copilot --ui-server pushes. It holds what the
// events.jsonl decoder would, plus the assistant text of a turn still running. It is safe for concurrent use.
type ServerReader struct {
	mu   sync.Mutex
	h    *held
	dec  *copilotDecoder
	live map[string]*liveText // messageId -> the reply's text so far

	conn        *uiConn                 // set only while a connection that passed its ownership check is up
	unjudged    bool                    // nobody can tell whose the latest connection is, so its prompts stay hidden
	handles     map[string]AnswerHandle // by requestId
	dialogs     map[string]bool         // prompts with no handle, by request id; false once closed
	handleCalls map[string]string       // toolCallId -> requestId
	ends        map[string]HandleEnd    // by requestId
	endCalls    map[string]string
	applied     chan struct{}

	marks        map[string]callMark // call items shown to a client, by the id it has them under
	handlesMoved bool                // a handle opened, closed or dropped since Restated last looked
	answering    map[string]bool     // requests Answer is sending now
	ours         map[string]bool     // requests Answer got the server to take
	closed       []string            // permission requests closed since TerminalClosed last looked
	asked        []string            // permission requests asked since Asked last looked
	overtaken    int64               // 0 unless an open permission prompt has been overtaken
	caughtUp     bool                // the connection has listed what was open when it was made
	dropped      map[string]bool     // permission requests unanswered when a connection was lost
	moved        chan struct{}
}

type liveText struct {
	b    strings.Builder
	full bool // over the cap: the file has the whole reply, so no more is held
}

func NewServerReader(o Options) *ServerReader {
	o.Harness = "copilot"
	return &ServerReader{h: newHeld(o, true), dec: newCopilotDecoder(o.MaxOutput), live: map[string]*liveText{}, moved: make(chan struct{}, 1)}
}

// Feed takes one JSON-RPC message from the server. Anything that is not a session event is ignored.
func (r *ServerReader) Feed(msg []byte) { r.feed("", msg) }

// feed ignores events of other sessions when session is set.
func (r *ServerReader) feed(session string, msg []byte) {
	var m struct {
		Method string `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Event     struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				AgentID   string          `json:"agentId"`
				Timestamp string          `json:"timestamp"`
				Data      json.RawMessage `json:"data"`
			} `json:"event"`
		} `json:"params"`
	}
	if json.Unmarshal(msg, &m) != nil || m.Method != "session.event" || m.Params.Event.Type == "" {
		return
	}
	if session != "" && m.Params.SessionID != session {
		return
	}
	ev := m.Params.Event
	r.mu.Lock()
	defer r.mu.Unlock()
	r.promptEvent(ev.Type, ev.Data)
	switch ev.Type {
	case "tool.execution_complete":
		r.callFinished(ev.Data)
	case "assistant.message_delta":
		var d copilotData
		// A subagent's text folds into its parent's tool call, as in the file.
		if json.Unmarshal(ev.Data, &d) != nil || ev.AgentID != "" || d.ParentToolCallID != "" || d.MessageID == "" || d.DeltaContent == "" {
			return
		}
		lt := r.live[d.MessageID]
		if lt == nil {
			lt = &liveText{}
			r.live[d.MessageID] = lt
		}
		if lt.full {
			return
		}
		if lt.b.Len()+len(d.DeltaContent) > maxText*2 {
			lt.full = true
			return
		}
		lt.b.WriteString(d.DeltaContent)
		if text := strings.TrimSpace(lt.b.String()); text != "" {
			r.h.emit([]emission{{Item: Item{ID: d.MessageID, Kind: KindAssistant, At: ev.Timestamp, Text: cutTo(text, maxText, "…")}}})
		}
		return
	case "assistant.message":
		var d copilotData
		if json.Unmarshal(ev.Data, &d) == nil {
			delete(r.live, d.MessageID)
		}
	case "abort", "session.shutdown":
		if ev.AgentID == "" {
			r.turnAborted()
		}
		clear(r.live)
	case "assistant.turn_end", "session.error":
		// Text that never got its final message is not held; the tab keeps what it showed.
		clear(r.live)
	}
	// Nobody can judge the server, so it adds only the assistant's words: cards, turn bounds and the rest come from the file.
	if r.unjudged && ev.Type != "assistant.message" {
		return
	}
	line, err := json.Marshal(copilotLine{Type: ev.Type, ID: ev.ID, Timestamp: ev.Timestamp, Data: ev.Data})
	if err != nil {
		return
	}
	if out, ok := r.dec.line(line); ok {
		r.h.emit(out)
	}
}

// Items is everything held, oldest first.
func (r *ServerReader) Items() []Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Item(nil), r.h.items...)
}

// Changed is the held items new or filled in since the last call.
func (r *ServerReader) Changed() []Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.h.changed()
}

const (
	handshakeWait  = 5 * time.Second
	maxFrame       = 8 << 20
	maxHeaderLine  = 1 << 10
	maxHeaderBlock = 8 << 10
)

// ObserveUIServer reads the events of one session from the Copilot --ui-server on loopback port into r, until
// the server goes away (an error) or ctx ends (nil). It sends connect, session.resume without a resume event,
// the two calls that list open prompts, and session.detach, and nothing in reply to what the server sends.
// Its connection has no ownership check, so it can never answer.
func ObserveUIServer(ctx context.Context, port int, sessionID string, r *ServerReader) error {
	return ObserveUIServerChecked(ctx, port, sessionID, r, nil)
}

// ObserveUIServerChecked is ObserveUIServer with verify run on the connection's own end once connect has succeeded and
// before the session id is sent. On OwnerPane r.Answer sends over this connection when, and only when, it is called; on
// OwnerUnknown the session is read and never answered; otherwise the connection is dropped and an error returned.
func ObserveUIServerChecked(ctx context.Context, port int, sessionID string, r *ServerReader, verify func(client netip.AddrPort) proctree.Owner) error {
	return observeUIServer(ctx, port, sessionID, r, verify, handshakeWait)
}

func observeUIServer(ctx context.Context, port int, sessionID string, r *ServerReader, verify func(client netip.AddrPort) proctree.Owner, wait time.Duration) error {
	d := net.Dialer{Timeout: wait}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	br := bufio.NewReader(conn)
	c := &uiConn{conn: conn, session: sessionID, done: make(chan struct{}), replies: map[int]chan rpcReply{}}
	defer r.detach(c)

	_ = conn.SetDeadline(time.Now().Add(wait))
	// The server accepts connect with no token and ignores a wrong one, so none is sent.
	// Nothing the server says is kept until the check has judged it.
	if err := c.call(br, "connect", map[string]any{}, nil, wait); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	owner := proctree.OwnerPane
	if verify != nil {
		owner = verify(conn.LocalAddr().(*net.TCPAddr).AddrPort())
	}
	if owner != proctree.OwnerPane && owner != proctree.OwnerUnknown {
		return errors.New("the listener is not the ship's own")
	}
	// Set before session.resume: prompts can arrive ahead of its reply.
	r.judge(owner == proctree.OwnerUnknown)
	// disableResume keeps the server from recording a resume of a session the engineer is in.
	if err := c.call(br, "session.resume", map[string]any{"sessionId": sessionID, "disableResume": true}, r, wait); err != nil {
		return fmt.Errorf("session.resume: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})

	// Their replies are applied by the read loop: a server that never sends them holds nothing up.
	recovery, unreplied := map[int]bool{}, 2
	for _, method := range []string{"session.ui.snapshot", "session.permissions.pendingRequests"} {
		id := c.id()
		recovery[id] = true
		if err := c.send(id, method, map[string]any{"sessionId": sessionID}, wait); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
	}
	if verify != nil && owner == proctree.OwnerPane {
		r.attach(c)
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = c.send(c.id(), "session.detach", map[string]any{"sessionId": sessionID}, time.Second)
			conn.Close()
		case <-stop:
		}
	}()
	for {
		body, err := readFrame(br)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		var m rpcReply
		if json.Unmarshal(body, &m) == nil && m.ID != nil && m.Method == "" {
			switch {
			case !recovery[*m.ID]:
				c.deliver(m)
			default:
				if !m.failed() {
					r.recovered(m.Result)
				}
				if unreplied--; unreplied == 0 {
					r.catchUp()
				}
			}
		} else {
			r.feed(sessionID, body)
		}
		r.frameApplied()
	}
}

func (r *ServerReader) judge(unjudged bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unjudged = unjudged
}

func (r *ServerReader) attach(c *uiConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.conn = c
}

// detach drops every handle with the connection: the next one asks the server what is still open.
func (r *ServerReader) detach(c *uiConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn == c {
		r.conn = nil
	}
	for id, h := range r.handles {
		if h.Kind == HandlePermission && !r.ours[id] {
			if r.dropped == nil {
				r.dropped = map[string]bool{}
			}
			r.dropped[id] = true
		}
	}
	r.caughtUp = false
	r.dropHandles()
	close(c.done)
}

// catchUp overtakes a prompt that outlived a connection: what closed or hid it may have gone unread.
func (r *ServerReader) catchUp() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.caughtUp = true
	for id := range r.dropped {
		if h, open := r.handles[id]; open && h.Kind == HandlePermission {
			r.overtake()
		}
	}
	r.dropped = nil
}

// PromptsRead is PermissionPending, and whether the connection that is up has listed what was open when it was made.
// They are read together, so a reconnect between two reads cannot look like a server with nothing open.
func (r *ServerReader) PromptsRead() (pending, caughtUp bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.permissionPending(), r.caughtUp
}

// nextApplied is closed once the reader has applied the next frame from the server.
func (r *ServerReader) nextApplied() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.applied == nil {
		r.applied = make(chan struct{})
	}
	return r.applied
}

func (r *ServerReader) frameApplied() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.applied != nil {
		close(r.applied)
		r.applied = nil
	}
}

// rpcReply is a JSON-RPC response; one with a method is the server's own request or notification.
type rpcReply struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (m rpcReply) failed() bool { return len(m.Error) > 0 && !bytes.Equal(m.Error, []byte("null")) }

// uiConn is one connection's writing side: its request ids and who waits for which reply.
type uiConn struct {
	conn    net.Conn
	session string
	done    chan struct{} // closed when the connection is over

	write sync.Mutex // one frame at a time

	mu      sync.Mutex
	last    int
	replies map[int]chan rpcReply
}

func (c *uiConn) id() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last++
	return c.last
}

// expect takes an id whose reply will be delivered on the channel.
func (c *uiConn) expect() (int, <-chan rpcReply) {
	id, ch := c.id(), make(chan rpcReply, 1)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replies[id] = ch
	return id, ch
}

func (c *uiConn) forget(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.replies, id)
}

// deliver never blocks the read loop.
func (c *uiConn) deliver(m rpcReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.replies[*m.ID]; ch != nil {
		delete(c.replies, *m.ID)
		ch <- m
	}
}

func (c *uiConn) send(id int, method string, params map[string]any, within time.Duration) error {
	c.write.Lock()
	defer c.write.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(within))
	err := writeFrame(c.conn, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		c.conn.Close() // part of a frame may be out
	}
	return err
}

// call sends one request and reads until its response, feeding the events that arrive meanwhile. It is for
// the handshake, before the read loop runs. A nil r discards those events.
func (c *uiConn) call(br *bufio.Reader, method string, params map[string]any, r *ServerReader, wait time.Duration) error {
	id := c.id()
	if err := c.send(id, method, params, wait); err != nil {
		return err
	}
	for {
		body, err := readFrame(br)
		if err != nil {
			return err
		}
		var m rpcReply
		if json.Unmarshal(body, &m) != nil {
			continue
		}
		if m.ID != nil && m.Method == "" && *m.ID == id {
			if m.failed() {
				return errors.New(string(m.Error))
			}
			return nil
		}
		if r != nil {
			r.feed(c.session, body)
			r.frameApplied()
		}
	}
}

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return err
}

func readFrame(br *bufio.Reader) ([]byte, error) {
	n := -1
	block := 0
	for {
		line, err := readHeaderLine(br)
		if err != nil {
			return nil, err
		}
		if block += len(line); block > maxHeaderBlock {
			return nil, errors.New("frame header too long")
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(strings.ToLower(line), "content-length:"); ok {
			n, err = strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return nil, err
			}
		}
	}
	if n < 0 || n > maxFrame {
		return nil, fmt.Errorf("bad frame length %d", n)
	}
	body := make([]byte, n)
	_, err := io.ReadFull(br, body)
	return body, err
}

// readHeaderLine reads one header line, refusing one that runs past maxHeaderLine.
func readHeaderLine(br *bufio.Reader) (string, error) {
	var line []byte
	for {
		b, err := br.ReadByte()
		if err != nil {
			return "", err
		}
		if b == '\n' {
			return string(line), nil
		}
		if line = append(line, b); len(line) > maxHeaderLine {
			return "", errors.New("frame header line too long")
		}
	}
}
