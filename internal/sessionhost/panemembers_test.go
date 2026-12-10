package sessionhost

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAHungMemberDropsOnlyItsOwnPanes(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "pm")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "tmux")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(dir, "fleet.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", live, "kill-server").Run()
		_ = os.RemoveAll(home)
	})
	spec := SessionSpec{Name: "fleet-ship", Dir: home, Argv: []string{"sleep", "600"}, Anchor: true,
		PaneOptions: [][2]string{{"statusline", "{}"}}}
	if err := NewServer(tmux, live).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	// A stopped tmux server accepts a connection and never answers. It sorts first, so reads made in turn would stop at it.
	hung := filepath.Join(dir, "a-hung.sock")
	l, err := net.Listen("unix", hung)
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan net.Conn, 4)
	t.Cleanup(func() {
		_ = l.Close()
		for len(held) > 0 {
			_ = (<-held).Close()
		}
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held <- c
		}
	}()

	// The tick's deadline passes once the live member has answered.
	ctx, deadline := context.WithCancel(context.Background())
	defer deadline()
	o := tmuxOps{tmux: tmux, home: home, readPanes: func(c context.Context, srv serverOps) ([]LivePane, error) {
		if srv.srv.socket != live {
			return srv.ReadLivePanes(c)
		}
		defer deadline()
		return srv.ReadLivePanes(context.Background())
	}}

	type read struct {
		panes []LivePane
		err   error
	}
	done := make(chan read, 1)
	go func() {
		panes, err := o.ReadLivePanes(ctx)
		done <- read{panes, err}
	}()
	select {
	case got := <-done:
		if got.err != nil || len(got.panes) != 1 || got.panes[0].Session != "fleet-ship" {
			t.Errorf("panes = %v, %v; want the live member's kept and no error", got.panes, got.err)
		}
	case <-time.After(20 * time.Second): // a failure cap
		t.Fatal("the read never returned: a hung member holds back the others")
	}
}
