// Package pipeproto is the framing of the session host pipe, shared by the host and its client.
package pipeproto

import (
	"errors"
	"io"
)

const (
	Protocol   = 1
	MaxPayload = 1 << 20

	KindJSON   byte = 'J'
	KindOutput byte = 'B'
)

// ErrTooLarge is a frame whose payload is over MaxPayload.
var ErrTooLarge = errors.New("the frame is too large")

var errNotImplemented = errors.New("not implemented")

func WriteFrame(w io.Writer, kind byte, payload []byte) error { return errNotImplemented }

func ReadFrame(r io.Reader) (kind byte, payload []byte, err error) { return 0, nil, errNotImplemented }

// WriteOutput writes one output frame of the stream.
func WriteOutput(w io.Writer, stream uint32, data []byte) error { return errNotImplemented }

// SplitOutput is the stream id and bytes of an output frame's payload.
func SplitOutput(payload []byte) (stream uint32, data []byte, err error) {
	return 0, nil, errNotImplemented
}
