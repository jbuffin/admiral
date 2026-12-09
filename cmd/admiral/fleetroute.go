package main

import (
	"context"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// hostState is what the ship cards need to know of the servers: whether any member is lost, and every unreadable name.
func hostState(view sessionhost.Servers) (lost bool, unreadable []string) { return false, nil }

// wallClockEnderVia ends a ship's harness on the server the resolver finds it on.
func wallClockEnderVia(res sessionhost.Resolver) func(session string, minutes int) error {
	return func(string, int) error { return nil }
}

// titleSetter writes a ship's title options on the server the resolver finds it on.
func titleSetter(res sessionhost.Resolver) func(ctx context.Context, session string, opts map[string]string) error {
	return func(context.Context, string, map[string]string) error { return nil }
}
