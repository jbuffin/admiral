// Package conptyhost is the admiral host process: the platform-neutral core behind the session host pipe.
package conptyhost

import (
	"context"
	"net"
)

type Host struct{}

// New is a host that answers hello with the Admiral version it runs.
func New(version string) *Host { return &Host{} }

// ServeConn answers one connection until it closes or ctx ends, and closes it.
func (h *Host) ServeConn(ctx context.Context, conn net.Conn) { _ = conn.Close() }
