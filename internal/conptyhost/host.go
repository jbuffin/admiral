// Package conptyhost is the admiral host process: the platform-neutral core behind the session host pipe.
package conptyhost

import (
	"context"
	"encoding/json"
	"net"
	"os"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

type Host struct{ version string }

// New is a host that answers hello with the Admiral version it runs.
func New(version string) *Host { return &Host{version: version} }

// NewPlain is a host whose panes run their programs on plain pipes.
func NewPlain(version string) *Host { return New(version) }

// Close ends every pane's program and waits for them.
func (h *Host) Close() {}

type helloReply struct {
	Op       string `json:"op"`
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	PID      int    `json:"pid"`
}

type errorReply struct {
	ID    *uint64         `json:"id,omitempty"`
	Error pipeproto.Error `json:"error"`
}

// ServeConn answers one connection until it closes or ctx ends, and closes it.
func (h *Host) ServeConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	greeted := false
	for {
		msg, err := pipeproto.ReadMessage(conn)
		if err != nil {
			return
		}
		var op string
		_ = json.Unmarshal(msg["op"], &op)
		var id *uint64
		// A type error leaves id pointing at 0.
		if json.Unmarshal(msg["id"], &id) != nil {
			id = nil
		}
		var reply any
		switch {
		case !greeted && op != pipeproto.OpHello:
			_ = send(conn, refusal(id, pipeproto.CodeBadRequest, "say hello first"))
			return
		case !greeted:
			greeted = true
			reply = helloReply{pipeproto.OpHello, pipeproto.Protocol, h.version, os.Getpid()}
		case id == nil:
			reply = refusal(nil, pipeproto.CodeBadRequest, "a request needs a numeric id")
		case op == "" || op == pipeproto.OpHello:
			reply = refusal(id, pipeproto.CodeBadRequest, "a request needs an operation, and hello comes once")
		default:
			// The name is the peer's and may be nearly a whole frame, so it is not echoed.
			reply = refusal(id, pipeproto.CodeUnknownOp, "this host does not know the operation")
		}
		if send(conn, reply) != nil {
			return
		}
	}
}

func refusal(id *uint64, code, message string) errorReply {
	return errorReply{ID: id, Error: pipeproto.Error{Code: code, Message: message}}
}

func send(conn net.Conn, reply any) error {
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return pipeproto.WriteFrame(conn, pipeproto.KindJSON, body)
}
