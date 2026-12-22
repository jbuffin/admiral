// The session host pipe's frames, checked against hand-written bytes.
package pipeproto_test

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// A 4-byte big-endian payload length, the kind byte, then the payload.
var (
	jsonFrame   = []byte{0, 0, 0, 2, 'J', '{', '}'}
	outputFrame = []byte{0, 0, 0, 6, 'B', 1, 2, 3, 4, 'h', 'i'}
)

func TestFramesAreLengthKindPayload(t *testing.T) {
	var b bytes.Buffer
	if err := pipeproto.WriteFrame(&b, pipeproto.KindJSON, []byte("{}")); err != nil || !bytes.Equal(b.Bytes(), jsonFrame) {
		t.Errorf("WriteFrame = % x, %v; want % x", b.Bytes(), err, jsonFrame)
	}
	b.Reset()
	if err := pipeproto.WriteOutput(&b, 0x01020304, []byte("hi")); err != nil || !bytes.Equal(b.Bytes(), outputFrame) {
		t.Errorf("WriteOutput = % x, %v; want % x", b.Bytes(), err, outputFrame)
	}
}

func TestReadFrameTakesOneFrameAtATimeFromAStreamThatDribbles(t *testing.T) {
	r := iotest.OneByteReader(bytes.NewReader(append(append([]byte{}, jsonFrame...), outputFrame...)))
	kind, payload, err := pipeproto.ReadFrame(r)
	if err != nil || kind != 'J' || string(payload) != "{}" {
		t.Fatalf("first frame = %q %q, %v; want J {}", kind, payload, err)
	}
	kind, payload, err = pipeproto.ReadFrame(r)
	if err != nil || kind != 'B' {
		t.Fatalf("second frame = %q, %v; want B", kind, err)
	}
	stream, data, err := pipeproto.SplitOutput(payload)
	if err != nil || stream != 0x01020304 || string(data) != "hi" {
		t.Errorf("SplitOutput = %#x %q, %v; want 0x01020304 hi", stream, data, err)
	}
	if _, _, err := pipeproto.ReadFrame(r); err != io.EOF {
		t.Errorf("ReadFrame after the last frame = %v, want io.EOF", err)
	}
}

func TestReadFrameTellsACutFrameFromTheEnd(t *testing.T) {
	for name, c := range map[string]struct {
		in   []byte
		want error
	}{
		"nothing":            {nil, io.EOF},
		"part of the length": {jsonFrame[:3], io.ErrUnexpectedEOF},
		"no kind":            {jsonFrame[:4], io.ErrUnexpectedEOF},
		"no payload":         {jsonFrame[:5], io.ErrUnexpectedEOF},
		"part of a payload":  {jsonFrame[:6], io.ErrUnexpectedEOF},
	} {
		if _, _, err := pipeproto.ReadFrame(bytes.NewReader(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%s: ReadFrame = %v, want %v", name, err, c.want)
		}
	}
}

func TestAPayloadOfOneMiBPassesAndOneByteMoreDoesNot(t *testing.T) {
	const mib = 1 << 20
	var b bytes.Buffer
	if err := pipeproto.WriteFrame(&b, pipeproto.KindJSON, make([]byte, mib)); err != nil {
		t.Fatalf("WriteFrame of 1 MiB: %v", err)
	}
	if _, payload, err := pipeproto.ReadFrame(&b); err != nil || len(payload) != mib {
		t.Fatalf("ReadFrame of 1 MiB = %d bytes, %v", len(payload), err)
	}
	b.Reset()
	if err := pipeproto.WriteFrame(&b, pipeproto.KindJSON, make([]byte, mib+1)); !errors.Is(err, pipeproto.ErrTooLarge) || b.Len() != 0 {
		t.Errorf("WriteFrame over 1 MiB = %v with %d bytes written, want ErrTooLarge and none", err, b.Len())
	}
	// The length alone refuses it: no payload follows, and none is waited for.
	if _, _, err := pipeproto.ReadFrame(bytes.NewReader([]byte{0, 0x10, 0, 1, 'J'})); !errors.Is(err, pipeproto.ErrTooLarge) {
		t.Errorf("ReadFrame of a length over 1 MiB = %v, want ErrTooLarge", err)
	}
}

func TestTheStreamIDCountsTowardTheLimit(t *testing.T) {
	const most = 1<<20 - 4
	var b bytes.Buffer
	if err := pipeproto.WriteOutput(&b, 1, make([]byte, most)); err != nil {
		t.Errorf("WriteOutput of the most bytes one frame holds: %v", err)
	}
	b.Reset()
	if err := pipeproto.WriteOutput(&b, 1, make([]byte, most+1)); !errors.Is(err, pipeproto.ErrTooLarge) || b.Len() != 0 {
		t.Errorf("WriteOutput one byte over = %v with %d bytes written, want ErrTooLarge and none", err, b.Len())
	}
}

func TestAnOutputPayloadNeedsItsStreamID(t *testing.T) {
	if stream, data, err := pipeproto.SplitOutput([]byte{0, 0, 0, 7}); err != nil || stream != 7 || len(data) != 0 {
		t.Errorf("SplitOutput of a stream id alone = %d %q, %v; want stream 7 and no bytes", stream, data, err)
	}
	if _, _, err := pipeproto.SplitOutput([]byte{0, 0, 7}); err == nil {
		t.Error("SplitOutput of 3 bytes succeeded")
	}
}
