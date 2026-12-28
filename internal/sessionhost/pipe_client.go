package sessionhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"unicode"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/textsafe"
)

// minHostProtocol is the oldest host the server can still launch and watch ships through.
const minHostProtocol = pipeproto.ProtocolSetOptionsIf

// outgoing is one request's frame.
type outgoing struct {
	id    uint64
	frame []byte
}

// pipeClient is one control connection to a session host.
type pipeClient struct {
	conn net.Conn
	// hostVersion is what the host's hello said it runs.
	hostVersion string
	// Unbuffered, so a canceled call gives up without cutting a frame in two.
	frames chan outgoing
	// cancel wakes the writer for abandoned.
	cancel chan struct{}
	done   chan struct{} // closed once the connection is lost or closed
	once   sync.Once
	cause  error // why done closed; read only after it has

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan map[string]json.RawMessage
	// abandoned are the requests the host has yet to be told the caller gave up on.
	abandoned []uint64
	// events takes each pushed message, on the reader goroutine, so all of them are applied before a later synced completes its call.
	events func(map[string]json.RawMessage)
}

// newPipeClient says hello on conn; ctx bounds the handshake alone.
func newPipeClient(ctx context.Context, conn net.Conn, version string) (*pipeClient, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	hostVersion, err := greetUsable(conn, version)
	if !stop() {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c := &pipeClient{
		conn:        conn,
		hostVersion: hostVersion,
		frames:      make(chan outgoing),
		cancel:      make(chan struct{}, 1),
		done:        make(chan struct{}),
		pending:     map[uint64]chan map[string]json.RawMessage{},
	}
	go c.write()
	go c.read()
	return c, nil
}

// greetUsable is handshake with a host too old to use refused.
func greetUsable(conn net.Conn, version string) (hostVersion string, err error) {
	protocol, hostVersion, err := handshake(conn, version)
	if err == nil && protocol < minHostProtocol {
		return "", &OutdatedError{Version: hostVersion, Protocol: protocol}
	}
	return hostVersion, err
}

// handshake says hello and returns what the host speaks and runs, whether or not this client can use it.
func handshake(conn net.Conn, version string) (protocol int, hostVersion string, err error) {
	body, err := json.Marshal(map[string]any{"op": pipeproto.OpHello, "protocol": pipeproto.Protocol, "version": version})
	if err != nil {
		return 0, "", err
	}
	if err := pipeproto.WriteFrame(conn, pipeproto.KindJSON, body); err != nil {
		return 0, "", unavailable(err)
	}
	reply, err := pipeproto.ReadMessage(conn)
	if err != nil {
		return 0, "", unavailable(err)
	}
	if err := replyError(reply); err != nil {
		return 0, "", err
	}
	// A reply with no protocol is below every minimum.
	_ = json.Unmarshal(reply["protocol"], &protocol)
	_ = json.Unmarshal(reply["version"], &hostVersion)
	return protocol, cleanMessage(hostVersion), nil
}

func unavailable(cause error) error { return fmt.Errorf("%w: %w", ErrHostUnavailable, cause) }

// call sends op with params' fields and decodes the reply into result.
func (c *pipeClient) call(ctx context.Context, op string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fields, err := requestFields(params)
	if err != nil {
		return err
	}
	replies := make(chan map[string]json.RawMessage, 1)
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.pending[id] = replies
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	fields["id"], fields["op"] = id, op
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	frame, err := pipeproto.Frame(pipeproto.KindJSON, body)
	if errors.Is(err, pipeproto.ErrTooLarge) {
		return &LimitError{Msg: fmt.Sprintf("the request is too large to send to the session host: %d bytes and at most %d fit", len(body), pipeproto.MaxPayload)}
	}
	if err != nil {
		return err
	}
	select {
	case c.frames <- outgoing{id, frame}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return unavailable(c.cause)
	}
	select {
	case reply := <-replies:
		return decodeReply(reply, result)
	case <-ctx.Done():
		c.abandon(id)
		return ctx.Err()
	case <-c.done:
		// A reply read just before the hang-up still counts.
		select {
		case reply := <-replies:
			return decodeReply(reply, result)
		default:
			return unavailable(c.cause)
		}
	}
}

func requestFields(params any) (map[string]any, error) {
	fields := map[string]any{}
	if params == nil {
		return fields, nil
	}
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("sessionhost: request fields must be a JSON object: %w", err)
	}
	for name, value := range raw {
		if name == "id" || name == "op" || name == "error" || name == "event" {
			return nil, fmt.Errorf("sessionhost: %q is a reserved field name", name)
		}
		fields[name] = value
	}
	return fields, nil
}

func decodeReply(reply map[string]json.RawMessage, result any) error {
	if err := replyError(reply); err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, result)
}

func replyError(reply map[string]json.RawMessage) error {
	raw, failed := reply["error"]
	if !failed {
		return nil
	}
	var e pipeproto.Error
	if err := json.Unmarshal(raw, &e); err != nil {
		return fmt.Errorf("sessionhost: the host's error cannot be read: %w", err)
	}
	message := cleanMessage(e.Message)
	var sentinel error
	switch e.Code {
	case pipeproto.CodeNoSession:
		sentinel = ErrNoSession
	case pipeproto.CodePaneGone:
		sentinel = ErrPaneGone
	case pipeproto.CodePaneDead:
		sentinel = ErrPaneDead
	case pipeproto.CodeSessionExists:
		sentinel = ErrSessionExists
	case pipeproto.CodeNotEmpty:
		sentinel = ErrHostNotEmpty
	case pipeproto.CodeUnknownOp:
		sentinel = ErrHostOutdated
	case pipeproto.CodeLimit:
		return &LimitError{Msg: message}
	default:
		return errors.New("sessionhost: " + message)
	}
	if message == "" {
		return sentinel
	}
	return fmt.Errorf("%w: %s", sentinel, message)
}

// maxMessage bounds how much of a host's words one error carries.
const maxMessage = 4 << 10

// cleanMessage keeps a host's words from steering a terminal or a log.
func cleanMessage(s string) string {
	s = strings.ToValidUTF8(s[:min(len(s), maxMessage)], "")
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case textsafe.Hidden(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

// abandon has the writer tell the host, without making the caller wait.
func (c *pipeClient) abandon(id uint64) {
	c.mu.Lock()
	c.abandoned = append(c.abandoned, id)
	c.mu.Unlock()
	select {
	case c.cancel <- struct{}{}:
	default:
	}
}

func (c *pipeClient) write() {
	for {
		var next outgoing
		select {
		case next = <-c.frames:
		case <-c.cancel:
		case <-c.done:
			return
		}
		// The cancels go first, so the host hears of one before any later call.
		unsent, err := c.cancels(next.id)
		if err == nil && next.frame != nil && !unsent {
			_, err = c.conn.Write(next.frame)
		}
		if err != nil {
			c.lose(err)
			return
		}
	}
}

// cancels sends the waiting ones; unsent is true when next was given up before it left, so it never does.
func (c *pipeClient) cancels(next uint64) (unsent bool, err error) {
	c.mu.Lock()
	ids := c.abandoned
	c.abandoned = nil
	c.mu.Unlock()
	for _, id := range ids {
		if id == next {
			unsent = true
			continue
		}
		body, err := json.Marshal(map[string]any{"op": pipeproto.OpCancel, "request": id})
		if err != nil {
			return unsent, err
		}
		if err := pipeproto.WriteFrame(c.conn, pipeproto.KindJSON, body); err != nil {
			return unsent, err
		}
	}
	return unsent, nil
}

func (c *pipeClient) read() {
	// parts collects, per request, a reply too big for one frame.
	parts := map[uint64][]byte{}
	for {
		reply, err := pipeproto.ReadMessage(c.conn)
		if err != nil {
			c.lose(err)
			return
		}
		if reply, err = joinReply(parts, reply); err != nil {
			c.lose(err)
			return
		} else if reply == nil {
			continue
		}
		if raw, pushed := reply["event"]; pushed && string(raw) != `"`+pipeproto.EventSynced+`"` {
			c.mu.Lock()
			events := c.events
			c.mu.Unlock()
			if events != nil {
				events(reply)
			}
			continue
		}
		var id uint64
		if json.Unmarshal(reply["id"], &id) != nil {
			continue
		}
		c.mu.Lock()
		replies := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		// nil for a canceled call's late reply.
		if replies != nil {
			replies <- reply
		}
	}
}

// joinReply is msg, or nil while it is one part of a longer reply, or that reply once its last part is in.
func joinReply(parts map[uint64][]byte, msg map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if string(msg["event"]) != `"`+pipeproto.EventPart+`"` || msg["id"] == nil {
		return msg, nil
	}
	var part pipeproto.Part
	body, err := json.Marshal(msg)
	if err == nil {
		err = json.Unmarshal(body, &part)
	}
	if err != nil || part.ID == nil {
		return nil, fmt.Errorf("sessionhost: a part of a reply cannot be read: %v", err)
	}
	id := *part.ID
	parts[id] = append(parts[id], part.Data...)
	if !part.Last {
		return nil, nil
	}
	var whole map[string]json.RawMessage
	err = json.Unmarshal(parts[id], &whole)
	delete(parts, id)
	return whole, err
}

func (c *pipeClient) lose(cause error) {
	c.once.Do(func() {
		c.cause = cause
		close(c.done)
		_ = c.conn.Close()
	})
}

func (c *pipeClient) close() { c.lose(net.ErrClosed) }

func (c *pipeClient) onEvents(events func(map[string]json.RawMessage)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = events
}

func (c *pipeClient) lost() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}
