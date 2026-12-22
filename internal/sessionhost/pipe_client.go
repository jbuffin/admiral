package sessionhost

import (
	"context"
	"errors"
	"net"
)

// minHostProtocol is the oldest host the server can still launch and watch ships through.
const minHostProtocol = 1

// pipeClient is one control connection to a session host.
type pipeClient struct{}

// newPipeClient says hello on conn; ctx bounds the handshake alone.
func newPipeClient(ctx context.Context, conn net.Conn, version string) (*pipeClient, error) {
	_ = conn.Close()
	return nil, errors.New("not implemented")
}

// call sends op with params' fields and decodes the reply into result.
func (c *pipeClient) call(ctx context.Context, op string, params, result any) error {
	return errors.New("not implemented")
}

func (c *pipeClient) close() {}
