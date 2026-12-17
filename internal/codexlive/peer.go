package codexlive

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
)

// ErrMayNotAnswer is Reply's refusal, so a caller can fall back to another way of answering.
var ErrMayNotAnswer = errors.New("the server's process is not known to be the pane's")

// probeWait bounds the walk up the server's ancestors.
const probeWait = 5 * time.Second

// inPane is whether the socket's peer is the pane's process or descends from it. Unknown counts as no.
func inPane(nc net.Conn, cfg Config) bool {
	if cfg.PanePID <= 1 {
		return false
	}
	read := cfg.peerPID
	if read == nil {
		read = peerPID
	}
	pid, err := read(nc)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeWait)
	defer cancel()
	return proctree.DescendsFrom([]int{pid}, cfg.PanePID, proctree.Parent(ctx))
}

// MayAnswer is whether the server's process is the pane's or descends from it.
func (c *Conn) MayAnswer() bool { return c.mayAnswer }

// Reply answers the server request with the given id, and sends nothing when the client may not answer.
func (c *Conn) Reply(ctx context.Context, id json.RawMessage, result any) error {
	if !c.mayAnswer {
		return ErrMayNotAnswer
	}
	return c.send(ctx, map[string]any{"id": id, "result": result})
}
