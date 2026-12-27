//go:build !windows

package cli

import (
	"context"
	"errors"
	"net"
)

// dialPipe is a var so the tests can reach a host core in memory.
var dialPipe = func(context.Context, string) (net.Conn, error) {
	return nil, errors.New("a session host's pipe is reached only on Windows")
}
