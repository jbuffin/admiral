//go:build !windows

package main

import "net"

func netListen(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
