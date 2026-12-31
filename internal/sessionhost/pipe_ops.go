package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// op sends one request. An error from a canceled or lost call does not say the host did nothing.
func (h *pipeHost) op(ctx context.Context, name string, req pipeproto.Request) (pipeproto.Reply, error) {
	var reply pipeproto.Reply
	// The host answers end_harness only after the grace, so that is no silence.
	within := answerWithin + time.Duration(req.GraceMS)*time.Millisecond
	// One bound over the wait for a dial, the handshake and the call.
	limited, cancel := h.limit(ctx, within)
	defer cancel()
	c, err := h.connection(ctx, limited)
	if err != nil {
		return reply, err
	}
	err = c.call(limited, name, req, &reply)
	// A read changes nothing, so one whose connection ended under it is asked again of the host there now.
	if errors.Is(err, ErrHostUnavailable) && c.lost() && limited.Err() == nil && reads(name) {
		if c, err = h.connection(ctx, limited); err != nil {
			return reply, err
		}
		reply = pipeproto.Reply{}
		err = c.call(limited, name, req, &reply)
	}
	if err != nil && limited.Err() != nil && ctx.Err() == nil {
		return reply, pipeNoAnswer{}
	}
	return reply, err
}

// reads says name has no effect on the host; any other request may have reached it, so is never sent twice.
func reads(name string) bool {
	switch name {
	case pipeproto.OpCapture, pipeproto.OpHasSession, pipeproto.OpReadLivePanes, pipeproto.OpReadOption,
		pipeproto.OpReadOptions, pipeproto.OpReadOwnOption, pipeproto.OpReadPanePID, pipeproto.OpReadPaneSession,
		pipeproto.OpReadPaneStartCommand, pipeproto.OpReadPaneStarted, pipeproto.OpReadSession,
		pipeproto.OpReadSessionEnv, pipeproto.OpReadSessionOption, pipeproto.OpReadSessions:
		return true
	}
	return false
}

func (h *pipeHost) do(ctx context.Context, name string, req pipeproto.Request) error {
	_, err := h.op(ctx, name, req)
	return err
}

func (h *pipeHost) value(ctx context.Context, name string, req pipeproto.Request) (string, error) {
	reply, err := h.op(ctx, name, req)
	return reply.Value, err
}

// oneServer refuses a Target naming another server.
func oneServer(t Target) error {
	if t.Socket != "" && t.Pane != "" {
		return fmt.Errorf("sessionhost: pane %q names its own server, so its Target takes no Socket", t.Pane)
	}
	if t.Socket != "" && t.Socket != pipeproto.Socket {
		return fmt.Errorf("%w: %s is not the server of this host", ErrHostUnavailable, t.Socket)
	}
	return nil
}

func pipeOptions(opts []Option) []pipeproto.Option {
	out := make([]pipeproto.Option, len(opts))
	for i, o := range opts {
		out[i] = pipeproto.Option(o)
	}
	return out
}

func (h *pipeHost) SetOptions(ctx context.Context, t Target, opts []Option) error {
	if len(opts) == 0 {
		return ctx.Err()
	}
	if err := oneServer(t); err != nil {
		return err
	}
	return h.do(ctx, pipeproto.OpSetOptions, pipeproto.Request{Session: t.Session, Pane: string(t.Pane), Options: pipeOptions(opts)})
}

func (h *pipeHost) SetPaneOptionsIf(ctx context.Context, pane PaneID, held map[string]string, opts []Option) (bool, error) {
	reply, err := h.op(ctx, pipeproto.OpSetOptionsIf, pipeproto.Request{Pane: string(pane), Held: held, Options: pipeOptions(opts)})
	return reply.Wrote, err
}

func (h *pipeHost) SetPaneBatches(ctx context.Context, batches []PaneBatch) error {
	req := pipeproto.Request{}
	for _, b := range batches {
		req.Batches = append(req.Batches, pipeproto.Batch{Pane: string(b.Pane), Options: pipeOptions(b.Options), CrewOnly: b.CrewOnly})
	}
	return h.do(ctx, pipeproto.OpSetPaneBatches, req)
}

func (h *pipeHost) ReadOption(ctx context.Context, t Target, name string) (string, error) {
	if err := oneServer(t); err != nil {
		return "", err
	}
	return h.value(ctx, pipeproto.OpReadOption, pipeproto.Request{Session: t.Session, Pane: string(t.Pane), Name: name})
}

func (h *pipeHost) ReadOptions(ctx context.Context, t Target, names []string) (map[string]string, error) {
	if err := oneServer(t); err != nil {
		return nil, err
	}
	reply, err := h.op(ctx, pipeproto.OpReadOptions, pipeproto.Request{Session: t.Session, Pane: string(t.Pane), Names: names})
	if err != nil {
		return nil, err
	}
	if reply.Values == nil {
		reply.Values = map[string]string{}
	}
	return reply.Values, nil
}

func (h *pipeHost) ReadOwnOption(ctx context.Context, pane PaneID, name string) (string, error) {
	return h.value(ctx, pipeproto.OpReadOwnOption, pipeproto.Request{Pane: string(pane), Name: name})
}

func (h *pipeHost) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	return h.value(ctx, pipeproto.OpReadSessionOption, pipeproto.Request{Session: session, Name: name})
}

func (h *pipeHost) ReadSessionEnv(ctx context.Context, session, name string) (string, error) {
	return h.value(ctx, pipeproto.OpReadSessionEnv, pipeproto.Request{Session: session, Name: name})
}

func (h *pipeHost) ReadPaneSession(ctx context.Context, pane PaneID) (PaneSession, error) {
	reply, err := h.op(ctx, pipeproto.OpReadPaneSession, pipeproto.Request{Pane: string(pane)})
	if err != nil || reply.PaneSession == nil {
		return PaneSession{}, err
	}
	out := PaneSession{Session: reply.PaneSession.Session, Harness: reply.PaneSession.Harness}
	for _, p := range reply.PaneSession.Panes {
		out.Panes = append(out.Panes, SessionPane{ID: PaneID(p.ID), Dead: p.Dead, CrewName: p.CrewName, Launched: p.Launched, Activity: p.Activity, CrewHeld: p.CrewHeld})
	}
	return out, nil
}

func (h *pipeHost) ReadLivePanes(ctx context.Context) ([]LivePane, error) {
	reply, err := h.op(ctx, pipeproto.OpReadLivePanes, pipeproto.Request{})
	var out []LivePane
	for _, p := range reply.LivePanes {
		out = append(out, LivePane(p))
	}
	return out, err
}

func (h *pipeHost) ReadPaneStartCommand(ctx context.Context, pane PaneID) (string, error) {
	return h.value(ctx, pipeproto.OpReadPaneStartCommand, pipeproto.Request{Pane: string(pane)})
}

func (h *pipeHost) ReadPanePID(ctx context.Context, pane PaneID) (int, error) {
	reply, err := h.op(ctx, pipeproto.OpReadPanePID, pipeproto.Request{Pane: string(pane)})
	return reply.PID, err
}

// ReadPaneStarted is when the process ReadPanePID names was created, zero where the host cannot say.
func (h *pipeHost) ReadPaneStarted(ctx context.Context, pane PaneID) (time.Time, error) {
	reply, err := h.op(ctx, pipeproto.OpReadPaneStarted, pipeproto.Request{Pane: string(pane)})
	if err != nil || reply.Started == 0 {
		return time.Time{}, err
	}
	return time.Unix(0, reply.Started), nil
}

func (h *pipeHost) ReadSession(ctx context.Context, name string) (Session, error) {
	reply, err := h.op(ctx, pipeproto.OpReadSession, pipeproto.Request{Session: name})
	if err != nil {
		return Session{}, err
	}
	for _, s := range reply.Sessions {
		if row, listed := pipeRow(s); listed {
			return row, nil
		}
	}
	return Session{}, fmt.Errorf("%w: %s", ErrNoSession, name)
}

func (h *pipeHost) ReadSessions(ctx context.Context) ([]Session, error) {
	reply, err := h.op(ctx, pipeproto.OpReadSessions, pipeproto.Request{})
	if errors.Is(err, ErrNoHost) {
		return []Session{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Session{}
	for _, s := range reply.Sessions {
		if row, listed := pipeRow(s); listed {
			out = append(out, row)
		}
	}
	return out, nil
}

func (h *pipeHost) StartSession(ctx context.Context, spec SessionSpec) (PaneID, error) {
	wire := pipeproto.SessionSpec(spec)
	reply, err := h.op(ctx, pipeproto.OpStartSession, pipeproto.Request{Spec: &wire})
	return PaneID(reply.Pane), err
}

func (h *pipeHost) StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error) {
	wire := pipeproto.PaneSpec(spec)
	reply, err := h.op(ctx, pipeproto.OpStartPane, pipeproto.Request{Session: session, PaneSpec: &wire})
	return PaneID(reply.Pane), err
}

func (h *pipeHost) KillSession(ctx context.Context, name string) error {
	return h.do(ctx, pipeproto.OpKillSession, pipeproto.Request{Session: name})
}

func (h *pipeHost) KillTarget(ctx context.Context, t Target) error {
	if err := oneServer(t); err != nil {
		return err
	}
	if t.Pane != "" {
		return h.KillPane(ctx, t.Pane)
	}
	return h.KillSession(ctx, t.Session)
}

func (h *pipeHost) KillPane(ctx context.Context, pane PaneID) error {
	return h.do(ctx, pipeproto.OpKillPane, pipeproto.Request{Pane: string(pane)})
}

func (h *pipeHost) HasSession(ctx context.Context, name string) (bool, error) {
	reply, err := h.op(ctx, pipeproto.OpHasSession, pipeproto.Request{Session: name})
	if errors.Is(err, ErrNoHost) {
		return false, nil
	}
	return reply.Found, err
}

func (h *pipeHost) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	return h.do(ctx, pipeproto.OpEndHarness, pipeproto.Request{Session: session, Reason: reason, GraceMS: grace.Milliseconds()})
}

func (h *pipeHost) EndHarnessOf(ctx context.Context, t Target, reason string, grace time.Duration) error {
	if t.Pane != "" {
		return fmt.Errorf("sessionhost: a harness is ended by its session, not by pane %q", t.Pane)
	}
	if err := oneServer(t); err != nil {
		return err
	}
	return h.EndHarness(ctx, t.Session, reason, grace)
}

func (h *pipeHost) size(ctx context.Context, name string, req pipeproto.Request) (Size, pipeproto.Reply, error) {
	reply, err := h.op(ctx, name, req)
	return Size{Cols: reply.Cols, Rows: reply.Rows}, reply, err
}

func (h *pipeHost) Resize(ctx context.Context, pane PaneID, cols, rows int) (Size, error) {
	size, _, err := h.size(ctx, pipeproto.OpResize, pipeproto.Request{Pane: string(pane), Cols: cols, Rows: rows})
	return size, err
}

func (h *pipeHost) ResetSize(ctx context.Context, pane PaneID) (Size, error) {
	size, _, err := h.size(ctx, pipeproto.OpResetSize, pipeproto.Request{Pane: string(pane)})
	return size, err
}

func (h *pipeHost) Grow(ctx context.Context, pane PaneID, cols, rows int) (Size, SizeMemo, error) {
	size, reply, err := h.size(ctx, pipeproto.OpGrow, pipeproto.Request{Pane: string(pane), Cols: cols, Rows: rows})
	var memo SizeMemo
	if m := reply.Memo; m != nil {
		memo = SizeMemo{Before: Size{Cols: m.BeforeCols, Rows: m.BeforeRows}, Own: m.Own, Grown: m.Grown}
	}
	return size, memo, err
}

func (h *pipeHost) RestoreSize(ctx context.Context, pane PaneID, memo SizeMemo) (Size, error) {
	size, _, err := h.size(ctx, pipeproto.OpRestoreSize, pipeproto.Request{Pane: string(pane),
		Memo: &pipeproto.SizeMemo{BeforeCols: memo.Before.Cols, BeforeRows: memo.Before.Rows, Own: memo.Own, Grown: memo.Grown}})
	return size, err
}

func (h *pipeHost) Paste(ctx context.Context, pane PaneID, text string, keepLF bool) error {
	return h.do(ctx, pipeproto.OpPaste, pipeproto.Request{Pane: string(pane), Text: text, KeepLF: keepLF})
}

func (h *pipeHost) PasteMessage(ctx context.Context, pane PaneID, text string) error {
	return h.do(ctx, pipeproto.OpPasteMessage, pipeproto.Request{Pane: string(pane), Text: text})
}

// SendBytes sends nothing for no bytes, as the tmux host does.
func (h *pipeHost) SendBytes(ctx context.Context, pane PaneID, raw []byte) error {
	if pane != "" && len(raw) == 0 {
		return ctx.Err()
	}
	return h.do(ctx, pipeproto.OpSendBytes, pipeproto.Request{Pane: string(pane), Bytes: raw})
}

func (h *pipeHost) SendText(ctx context.Context, pane PaneID, text string) error {
	return h.do(ctx, pipeproto.OpSendText, pipeproto.Request{Pane: string(pane), Text: text})
}

func (h *pipeHost) SendKey(ctx context.Context, pane PaneID, key Key) error {
	return h.do(ctx, pipeproto.OpSendKey, pipeproto.Request{Pane: string(pane), Key: string(key)})
}

func (h *pipeHost) Capture(ctx context.Context, pane PaneID) (string, error) {
	return h.value(ctx, pipeproto.OpCapture, pipeproto.Request{Pane: string(pane)})
}
