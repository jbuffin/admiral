package ships

import (
	"context"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// newTestHost is a host on the socket, not yet run.
func newTestHost(tmux, sock string) sessionhost.SessionHost {
	h, _ := sessionhost.StartAt(tmux, sock)
	return h
}

// typingVia is a host whose typing goes through other Ops, so a test can make typing fail while the watcher keeps working.
type typingVia struct {
	sessionhost.SessionHost
	ops sessionhost.Ops
}

func (t typingVia) PasteMessage(ctx context.Context, pane sessionhost.PaneID, text string) error {
	return t.ops.PasteMessage(ctx, pane, text)
}

func (t typingVia) Paste(ctx context.Context, pane sessionhost.PaneID, text string, keepLF bool) error {
	return t.ops.Paste(ctx, pane, text, keepLF)
}

func (t typingVia) SendText(ctx context.Context, pane sessionhost.PaneID, text string) error {
	return t.ops.SendText(ctx, pane, text)
}

func (t typingVia) SendKey(ctx context.Context, pane sessionhost.PaneID, key sessionhost.Key) error {
	return t.ops.SendKey(ctx, pane, key)
}
