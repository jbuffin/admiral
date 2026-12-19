package shipconv

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestListenerBelongsToTheProcessThatListens(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil && runtime.GOOS != "linux" {
		t.Skip("no lsof")
	}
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

func TestAProcTreeListenerBelongsToThePaneThatStartedIt(t *testing.T) {
	root := t.TempDir()
	put := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5001 1 0 100 0 0 10 0\n")
	put("200/stat", "200 (copilot) S 150 200 200 0\n")
	put("150/stat", "150 (sh) S 1 150 150 0\n")
	if err := os.MkdirAll(filepath.Join(root, "200", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[5001]", filepath.Join(root, "200", "fd", "3")); err != nil {
		t.Fatal(err)
	}
	if !listenerBelongsToProc(root, 8080, 150) {
		t.Error("a listener under the pane's process was refused")
	}
	if listenerBelongsToProc(root, 8080, 777) {
		t.Error("a listener outside the pane's process tree was accepted")
	}
	if listenerBelongsToProc(root, 8081, 150) {
		t.Error("a port nobody listens on was accepted")
	}
}
