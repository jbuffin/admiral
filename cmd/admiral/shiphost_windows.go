package main

import (
	"fmt"
	"os"

	"github.com/jbuffin/admiral/internal/hostpipe"
)

var openShipHost = func(dir string, _ func() []string) (shipHost, error) {
	client, err := hostpipe.Open(dir, version)
	if err != nil {
		fmt.Fprintln(os.Stderr, "admiral: the session host cannot be readied, so ships are unavailable:", err)
		return pipeShipHost(noPipeClient{err}, version)
	}
	return pipeShipHost(client, version)
}
