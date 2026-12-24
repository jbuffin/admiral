//go:build !windows

package shipconv

// The lsof or /proc check of who listens on a port; Windows asks its TCP table instead.

import (
	"net"
	"os"
	"os/exec"
	"testing"
)

func TestListenerBelongsToTheProcessThatListens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if !listenerBelongsTo(port, os.Getpid()) {
		t.Error("a listener in the pane's own process was refused")
	}
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	if listenerBelongsTo(port, other.Process.Pid) {
		t.Error("a listener outside the pane's process tree was accepted")
	}
}
