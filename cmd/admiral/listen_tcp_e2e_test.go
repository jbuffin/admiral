//go:build e2e

package main

import (
	"errors"
	"net"
	"syscall"
	"testing"
)

// A failed LAN-port bind must be reported before the wildcard bind is tried, so the wildcard never
// overlaps a loopback listener on the same port: on Linux that overlap makes the move retire it.
func TestAFailedLANPortBindIsReportedBeforeTheWildcardBind(t *testing.T) {
	held, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	t.Setenv("ADMIRAL_E2E_LAN_PORT", portOf(blocker))

	_, err = listenTCP("0.0.0.0:" + portOf(held))
	var op *net.OpError
	if !errors.Is(err, syscall.EADDRINUSE) || !errors.As(err, &op) || !samePort(op.Addr.String(), "127.0.0.1:"+portOf(blocker)) {
		t.Fatalf("err = %v, want the LAN port's refusal, not the wildcard's", err)
	}
}

func portOf(ln net.Listener) string {
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	return p
}
