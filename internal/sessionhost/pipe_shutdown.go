package sessionhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// ShutdownHost says hello on conn, tells the host to end and closes conn. An outdated host is told too.
// With onlyIfEmpty a host that holds a session, or is at work on one, stays and this is ErrHostNotEmpty.
func ShutdownHost(ctx context.Context, conn net.Conn, version string, onlyIfEmpty bool) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	err := shutdown(conn, version, onlyIfEmpty)
	if !stop() && err != nil {
		return ctx.Err()
	}
	return err
}

func shutdown(conn net.Conn, version string, onlyIfEmpty bool) error {
	if _, _, err := handshake(conn, version); err != nil {
		return err
	}
	request := map[string]any{"id": 1, "op": pipeproto.OpShutdown}
	if onlyIfEmpty {
		request["only_if_empty"] = true
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err := pipeproto.WriteFrame(conn, pipeproto.KindJSON, body); err != nil {
		return unavailable(err)
	}
	reply, err := pipeproto.ReadMessage(conn)
	if err != nil {
		return unavailable(err)
	}
	// ErrHostOutdated, which unknown_op otherwise reads as, would send the caller round to shut it down again.
	if err := replyError(reply); errors.Is(err, ErrHostOutdated) {
		return fmt.Errorf("%w: it does not know the operation", ErrNoShutdown)
	} else {
		return err
	}
}
