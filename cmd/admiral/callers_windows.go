package main

import (
	"context"
	"net"
	"net/http"
	"net/netip"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/proctree"
)

// checkLocalCallers has a local connection trusted only when the program that made it can be: a sandboxed one reaches loopback too.
func checkLocalCallers(srv *http.Server) {
	srv.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		// Nothing is looked up here: this runs on the accept loop.
		return auth.WithCaller(ctx, func() (bool, bool) {
			client, cerr := netip.ParseAddrPort(c.RemoteAddr().String())
			server, serr := netip.ParseAddrPort(c.LocalAddr().String())
			if cerr != nil || serr != nil {
				return false, true
			}
			return proctree.TrustedCaller(client, server)
		})
	}
}
