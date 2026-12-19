package proctree

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeProc lays out the files /proc keeps: net/tcp and net/tcp6 rows, a stat file per pid, and an fd symlink per socket.
func fakeProc(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	// 0x1F90 is 8080. State 0A listens, 01 is established.
	write("net/tcp", head+
		"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5001 1 0 100 0 0 10 0\n"+
		"   1: 0100007F:1F91 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5002 1 0 100 0 0 10 0\n"+
		"   2: 0100007F:1F90 0100007F:D000 01 00000000:00000000 00:00000000 00000000  1000        0 5003 1 0 100 0 0 10 0\n")
	write("net/tcp6", head+
		"   0: 00000000000000000000000001000000:1F92 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5004 1 0 100 0 0 10 0\n")
	for pid, inode := range map[string]string{"200": "5001", "300": "5002", "400": "5004", "500": "5003"} {
		if err := os.MkdirAll(filepath.Join(root, pid, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("socket:["+inode+"]", filepath.Join(root, pid, "fd", "3")); err != nil {
			t.Fatal(err)
		}
	}
	write("200/stat", "200 (copilot) S 150 200 200 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 1 1 1\n")
	write("150/stat", "150 (a b) c) S 1 150 150 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 1 1 1\n")
	return root
}

func TestListenersAreTheProcessesHoldingTheListeningSocket(t *testing.T) {
	root := fakeProc(t)
	if got := ListenersOnPort(root, 8080); len(got) != 1 || got[0] != 200 {
		t.Errorf("port 8080 = %v, want [200]: the established row on the same port is not a listener", got)
	}
	if got := ListenersOnPort(root, 0x1F92); len(got) != 1 || got[0] != 400 {
		t.Errorf("an IPv6 listener = %v, want [400]", got)
	}
	if got := ListenersOnPort(root, 9999); len(got) != 0 {
		t.Errorf("a port nobody listens on = %v", got)
	}
}

func TestParentIsReadFromTheStatFileEvenWhenTheNameHasParentheses(t *testing.T) {
	root := fakeProc(t)
	parent := ParentFromProc(root)
	if ppid, ok := parent(200); !ok || ppid != 150 {
		t.Errorf("parent of 200 = %d %v, want 150", ppid, ok)
	}
	if ppid, ok := parent(150); !ok || ppid != 1 {
		t.Errorf("parent of 150 = %d %v, want 1", ppid, ok)
	}
	if _, ok := parent(999); ok {
		t.Error("an unknown pid has a parent")
	}
}
