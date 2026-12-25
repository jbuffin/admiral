package sessionhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// viewBuffer is how many output frames wait for a viewer before its join stops being read, so the host sees it lag.
const viewBuffer = 32

// joinID is the one request a join's connection makes.
const joinID = 1

type pipeView struct {
	conn   net.Conn
	snap   PaneSnapshot
	output chan []byte
	sized  chan Size
	done   chan struct{}
	left   chan struct{}
	once   sync.Once
}

// Join gives the pane its own connection; ctx bounds only the wait for the snapshot.
func (h *pipeHost) Join(ctx context.Context, pane PaneID) (View, error) {
	h.mu.Lock()
	ended := h.ended
	h.mu.Unlock()
	if ended {
		return nil, errPipeHostEnded()
	}
	limited, cancel := h.bound(ctx, answerWithin)
	defer cancel()
	v, err := h.join(limited, pane)
	if err != nil && limited.Err() != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unavailable(pipeNoAnswer{})
	}
	return v, err
}

func (h *pipeHost) join(ctx context.Context, pane PaneID) (View, error) {
	conn, err := h.dial(ctx)
	if err != nil {
		return nil, unavailable(err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	snap, err := openJoin(conn, h.version, pane)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	v := &pipeView{conn: conn, snap: snap, output: make(chan []byte, viewBuffer), sized: make(chan Size, 1),
		done: make(chan struct{}), left: make(chan struct{})}
	go v.read()
	return v, nil
}

// openJoin asks for the pane on a fresh connection and reads up to the first output.
func openJoin(conn net.Conn, version string, pane PaneID) (PaneSnapshot, error) {
	var none PaneSnapshot
	if _, err := greetUsable(conn, version); err != nil {
		return none, err
	}
	body, err := json.Marshal(map[string]any{"id": joinID, "op": pipeproto.OpJoin, "pane": pane})
	if err != nil {
		return none, err
	}
	if err := pipeproto.WriteFrame(conn, pipeproto.KindJSON, body); err != nil {
		return none, unavailable(err)
	}
	reply, err := pipeproto.ReadMessage(conn)
	if err != nil {
		return none, unavailable(err)
	}
	if err := replyError(reply); err != nil {
		return none, err
	}
	// A snapshot too big for one frame comes in parts.
	var whole []byte
	for {
		kind, payload, err := pipeproto.ReadFrame(conn)
		if err != nil {
			return none, unavailable(err)
		}
		// Output here fails the join below; other kinds are a newer host's, to be skipped.
		if kind != pipeproto.KindJSON && kind != pipeproto.KindOutput {
			continue
		}
		var part pipeproto.Part
		if err := json.Unmarshal(payload, &part); err != nil || part.Event != pipeproto.EventPart {
			whole = payload
			break
		}
		whole = append(whole, part.Data...)
		if part.Last {
			break
		}
	}
	var s pipeproto.Screen
	if err := json.Unmarshal(whole, &s); err != nil || s.Event != pipeproto.EventScreen {
		return none, fmt.Errorf("sessionhost: the host's snapshot cannot be read: %v", err)
	}
	return PaneSnapshot{
		AnswersQueries: true,
		Screen:         s.Screen, Scrollback: s.Scrollback,
		Cursor: Cursor{X: s.Cursor.X, Y: s.Cursor.Y, Visible: s.Cursor.Visible},
		Size:   Size{s.Cols, s.Rows},
		Modes: Modes{Alternate: s.Modes.Alternate, ApplicationCursor: s.Modes.ApplicationCursor,
			BracketedPaste: s.Modes.BracketedPaste, Mouse: s.Modes.Mouse, Focus: s.Modes.Focus},
	}, nil
}

func (v *pipeView) Snapshot() PaneSnapshot { return v.snap }
func (v *pipeView) Output() <-chan []byte  { return v.output }
func (v *pipeView) Sized() <-chan Size     { return v.sized }
func (v *pipeView) Done() <-chan struct{}  { return v.done }

func (v *pipeView) Leave() {
	v.once.Do(func() {
		close(v.left)
		_ = v.conn.Close()
	})
}

// read ends the view when the pane is gone, the host drops the join or the connection is lost.
func (v *pipeView) read() {
	defer func() {
		_ = v.conn.Close()
		// Done is for a view that ended by itself, and closes before Output, as on tmux.
		select {
		case <-v.left:
		default:
			close(v.done)
		}
		close(v.output)
	}()
	for {
		kind, payload, err := pipeproto.ReadFrame(v.conn)
		if err != nil {
			return
		}
		if kind == pipeproto.KindOutput {
			_, data, err := pipeproto.SplitOutput(payload)
			if err != nil {
				return
			}
			select {
			case v.output <- data:
			case <-v.left:
				return
			}
			continue
		}
		if kind != pipeproto.KindJSON {
			continue
		}
		var msg pipeproto.SizeChange
		if json.Unmarshal(payload, &msg) != nil || msg.Event == pipeproto.EventGone || msg.Event == pipeproto.EventLagged {
			return
		}
		if msg.Event == pipeproto.EventSize {
			select {
			case <-v.sized:
			default:
			}
			v.sized <- Size{msg.Cols, msg.Rows}
		}
	}
}
