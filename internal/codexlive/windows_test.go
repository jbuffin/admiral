//go:build windows

package codexlive_test

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/codexlive"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestMain(m *testing.M) {
	if err := testexe.OwnNewFiles(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestWindowsConnectsToASocketAndMayAnswerAServerInThePane(t *testing.T) {
	f := newFake(t, threadA)
	cfg := f.cfg()
	cfg.PanePID = os.Getppid()
	c, err := connect(t, cfg)
	if err != nil {
		t.Fatalf("connect over a real AF_UNIX socket: %v", err)
	}
	if !c.MayAnswer() {
		t.Error("MayAnswer = false for a server that descends from the pane's process")
	}
}

func TestWindowsPeerPIDOfARealSocketPairIsOurOwn(t *testing.T) {
	dir, err := os.MkdirTemp("", "pp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	accepted, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accepted.Close() })
	if pid, err := codexlive.PeerPID(c); err != nil || pid != os.Getpid() {
		t.Errorf("peer pid = %d, %v; want our own %d", pid, err, os.Getpid())
	}
}
