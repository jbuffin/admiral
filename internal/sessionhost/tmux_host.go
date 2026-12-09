package sessionhost

import (
	"context"
	"errors"
	"fmt"
)

// syncReads bounds the re-reads Sync does while a cut row leaves a session unread.
const syncReads = 5

// tmuxHost is SessionHost over today's control-mode Host and the one-shot Ops.
type tmuxHost struct {
	tmuxOps
	host *Host
}

func newTmuxHost(home string) *tmuxHost {
	ops := newTmuxOps(home)
	return &tmuxHost{tmuxOps: ops, host: New(ops.srv.tmux, ops.srv.socket)}
}

func (h *tmuxHost) Snapshot() ([]Session, bool)       { return h.host.Snapshot() }
func (h *tmuxHost) Subscribe() (<-chan Event, func()) { return h.host.Subscribe() }
func (h *tmuxHost) Ready() <-chan struct{}            { return h.host.Ready() }
func (h *tmuxHost) Known() bool                       { return h.host.Known() }
func (h *tmuxHost) Unreadable() []string              { return h.host.Unreadable() }

// Run without a tmux binary has nothing to connect to; every call then answers ErrHostUnavailable.
func (h *tmuxHost) Run(ctx context.Context) {
	if h.missing {
		<-ctx.Done()
		return
	}
	h.host.Run(ctx)
}

func (h *tmuxHost) Sync(ctx context.Context) error {
	if h.missing {
		return ErrHostUnavailable
	}
	for range syncReads {
		incomplete, err := h.host.read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: %v", ErrHostUnavailable, err)
		}
		if !incomplete {
			return nil
		}
	}
	return errors.New("sessionhost: tmux kept answering with cut rows, so the snapshot may miss a write")
}
