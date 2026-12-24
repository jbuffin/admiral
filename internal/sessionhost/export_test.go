package sessionhost

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

// StopTimedPolls, called before Run, leaves a host reading only when asked or when its server's sessions change.
func StopTimedPolls(host SessionHost) {
	view, station, _ := TmuxServers(host)
	station.pollEvery = time.Hour
	view.(*Set).pollEvery = time.Hour
}

// CutRows cuts the next n pane rows of session that h's server answers with, as tmux does mid-write; left counts those still to cut.
func CutRows(h *Host, session string, n int) (left func() int) {
	var remaining atomic.Int64
	remaining.Store(int64(n))
	h.cmdMu.Lock()
	defer h.cmdMu.Unlock()
	from, to := h.rep, make(chan reply, 16)
	h.rep = to
	go func() {
		defer close(to)
		for r := range from {
			for i, line := range r.lines {
				if f := strings.Split(line, sep); len(f) > 21 && f[1] == session && remaining.Load() > 0 {
					r.lines[i] = strings.Join(f[:21], sep) + sep
					remaining.Add(-1)
				}
			}
			to <- r
		}
	}()
	return func() int { return int(remaining.Load()) }
}

// PipeConnect says hello on conn and gives what sends one operation with no fields.
func PipeConnect(ctx context.Context, conn net.Conn) (call func(context.Context, string) error, closeClient func(), err error) {
	c, err := newPipeClient(ctx, conn, "test")
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, op string) error { return c.call(ctx, op, nil, nil) }, c.close, nil
}
