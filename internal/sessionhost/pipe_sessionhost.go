package sessionhost

import (
	"context"
	"errors"
	"net"
)

// NewPipeHost is the SessionHost over the session host pipe, reached through dial.
func NewPipeHost(dial func(context.Context) (net.Conn, error), version string) (SessionHost, error) {
	return nil, errors.New("sessionhost: the pipe host is not built")
}
