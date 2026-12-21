// Package testnet gives tests network endpoints that behave the same on a busy runner.
package testnet

import (
	"errors"
	"net"
	"testing"
)

// DroppedURL is an http URL whose every connection is closed before an answer: an offline
// station or machine. The port stays bound until the test ends, so a parallel test's server
// can never take it, as it can the port of a closed httptest.Server.
func DroppedURL(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err == nil {
				_ = c.Close()
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return "http://" + ln.Addr().String()
}
