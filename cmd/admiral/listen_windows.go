package main

import (
	"context"
	"net"
	"syscall"

	"golang.org/x/sys/windows"
)

// netListen holds the port exclusively: without it Windows lets another socket take loopback under a wildcard listener.
func netListen(addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			// SO_EXCLUSIVEADDRUSE is ^SO_REUSEADDR, which x/sys does not name.
			serr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, ^windows.SO_REUSEADDR, 1)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
