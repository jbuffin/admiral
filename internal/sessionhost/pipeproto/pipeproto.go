// Package pipeproto is the framing of the session host pipe, shared by the host and its client.
package pipeproto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// ProtocolSetOptionsIf is the first protocol with set_options_if.
	ProtocolSetOptionsIf = 2
	Protocol             = ProtocolSetOptionsIf
	MaxPayload           = 1 << 20

	KindJSON   byte = 'J'
	KindOutput byte = 'B'
)

const (
	OpHello = "hello"

	CodeNoSession  = "no_session"
	CodePaneGone   = "pane_gone"
	CodePaneDead   = "pane_dead"
	CodeLimit      = "limit"
	CodeUnknownOp  = "unknown_op"
	CodeNotEmpty   = "not_empty"
	CodeBadRequest = "bad_request"

	CodeSessionExists = "session_exists"
	// CodeFailed is any other refusal; only the message says what it was.
	CodeFailed = "failed"
)

// Error is the error field of a reply.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	// ErrTooLarge is a frame whose payload is over MaxPayload.
	ErrTooLarge = errors.New("the frame is too large")
	// ErrNotObject is a J frame that does not hold one JSON object.
	ErrNotObject = errors.New("the message is not a JSON object")
)

const (
	headerSize = 5
	streamSize = 4
)

// Frame is one frame's bytes; a payload over MaxPayload is ErrTooLarge.
func Frame(kind byte, payload []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, ErrTooLarge
	}
	frame := make([]byte, headerSize, headerSize+len(payload))
	binary.BigEndian.PutUint32(frame, uint32(len(payload)))
	frame[4] = kind
	return append(frame, payload...), nil
}

// WriteFrame writes the whole frame in one Write.
func WriteFrame(w io.Writer, kind byte, payload []byte) error {
	frame, err := Frame(kind, payload)
	if err != nil {
		return err
	}
	_, err = w.Write(frame)
	return err
}

// ReadFrame is the next frame; the end of the stream between frames is io.EOF, inside one io.ErrUnexpectedEOF.
func ReadFrame(r io.Reader) (kind byte, payload []byte, err error) {
	var head [headerSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	// Checked before anything is allocated: the length is the peer's claim.
	size := binary.BigEndian.Uint32(head[:4])
	if size > MaxPayload {
		return 0, nil, ErrTooLarge
	}
	payload = make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return head[4], payload, nil
}

// ReadMessage is the fields of the next J frame, skipping kinds it does not know.
func ReadMessage(r io.Reader) (map[string]json.RawMessage, error) {
	for {
		kind, payload, err := ReadFrame(r)
		if err != nil {
			return nil, err
		}
		if kind != KindJSON {
			continue
		}
		// A map, not a struct: struct fields match keys in any case, so "ID" would pass for "id".
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
			return nil, fmt.Errorf("%w: %d bytes", ErrNotObject, len(payload))
		}
		return fields, nil
	}
}

// WriteOutput writes one output frame of the stream.
func WriteOutput(w io.Writer, stream uint32, data []byte) error {
	if len(data) > MaxPayload-streamSize {
		return ErrTooLarge
	}
	payload := binary.BigEndian.AppendUint32(make([]byte, 0, streamSize+len(data)), stream)
	return WriteFrame(w, KindOutput, append(payload, data...))
}

// SplitOutput is the stream id and bytes of an output frame's payload.
func SplitOutput(payload []byte) (stream uint32, data []byte, err error) {
	if len(payload) < streamSize {
		return 0, nil, errors.New("an output frame has no stream id")
	}
	return binary.BigEndian.Uint32(payload), payload[streamSize:], nil
}
