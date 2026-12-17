package codexlive

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrMayNotAnswer is Reply's refusal, so a caller can fall back to another way of answering.
var ErrMayNotAnswer = errors.New("the server's process is not known to be the pane's")

// MayAnswer is whether the server's process is the pane's or descends from it.
func (c *Conn) MayAnswer() bool { return false }

// Reply answers the server request with the given id.
func (c *Conn) Reply(ctx context.Context, id json.RawMessage, result any) error {
	return errors.New("not implemented")
}
