package sessionhost

import (
	"context"
	"errors"
	"time"
)

// This file is the red-phase stub of unit u2; the implementation replaces it.

var errNotImplemented = errors.New("sessionhost: not implemented")

// SizeMemo is what Grow saw before it resized: RestoreSize puts it back.
type SizeMemo struct {
	Before Size
	Own    string // the window's own window-size option, "" when unset
	Grown  bool
}

func (o tmuxOps) Grow(ctx context.Context, pane PaneID, cols, rows int) (Size, SizeMemo, error) {
	return Size{}, SizeMemo{}, errNotImplemented
}

func (o tmuxOps) RestoreSize(ctx context.Context, pane PaneID, memo SizeMemo) (Size, error) {
	return Size{}, errNotImplemented
}

func (o tmuxOps) Paste(ctx context.Context, pane PaneID, text string, keepLF bool) error {
	return errNotImplemented
}

func (o tmuxOps) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	return "", errNotImplemented
}

func StopAnsweredOptions(value string) []Option { return nil }

func ActivityOptions(at time.Time) []Option { return nil }

func UnsetOptions(names ...string) []Option { return nil }

func StartAt(tmux, sock string) (SessionHost, *Host) {
	return &tmuxHost{tmuxOps: tmuxOps{missing: true}}, nil
}

func OpenAt(tmux, sock string) Ops { return tmuxOps{missing: true} }
