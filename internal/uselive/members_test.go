package uselive

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// memberServer starts a tmux server on its own short socket with one ship pane that has a statusline.
func memberServer(t *testing.T, tmux, ship string) sessionhost.Server {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ul")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "m.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	srv := sessionhost.NewServer(tmux, sock)
	err = srv.StartSession(sessionhost.SessionSpec{Name: ship, Dir: dir, Argv: []string{"sleep", "600"}, Anchor: true,
		PaneOptions: [][2]string{{"statusline", `{"session_id":"` + ship + `"}`}, {"harness", "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func shipsOf(panes []Pane) []string {
	var out []string
	for _, p := range panes {
		out = append(out, p.Ship)
	}
	slices.Sort(out)
	return out
}

func TestEveryMembersPanesAreMergedAndOneMembersErrorDropsOnlyItsOwn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	station, fleet := memberServer(t, tmux, "st-ship"), memberServer(t, tmux, "fleet-ship")
	// A server whose tmux binary can't run fails its read.
	broken := sessionhost.NewServer(filepath.Join(t.TempDir(), "no-tmux"), "/tmp/none.sock")
	members := []sessionhost.Server{station, fleet}
	tm := &Tmux{Servers: func() []sessionhost.Server { return members }, Harness: func(string) string { return "claude" }}

	tm.refresh(context.Background())
	got, err := tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Fatalf("panes = %v, %v; want both members' ships", shipsOf(got), err)
	}

	members = []sessionhost.Server{station, broken, fleet}
	tm.refresh(context.Background())
	got, err = tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Errorf("with one member broken: panes = %v, %v; want the others' kept and no error", shipsOf(got), err)
	}
}

func TestAHungMemberDropsOnlyItsOwnPanes(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir, err := os.MkdirTemp("/tmp", "ul")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// A stopped tmux server accepts a connection and never answers.
	sock := filepath.Join(dir, "hung.sock")
	l, err := net.Listen("unix", sock)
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
	hung, live := sessionhost.NewServer(tmux, sock), memberServer(t, tmux, "fleet-ship")

	liveRead := make(chan struct{})
	tm := &Tmux{
		Servers: func() []sessionhost.Server { return []sessionhost.Server{hung, live} },
		Harness: func(string) string { return "claude" },
		limit:   100 * time.Millisecond,
		read: func(ctx context.Context, srv sessionhost.Server) ([]sessionhost.LivePane, error) {
			if srv == hung {
				// Only reads made at once reach the live member while this one is still unanswered.
				select {
				case <-liveRead:
				case <-time.After(10 * time.Second): // a failure cap
					t.Error("the live member is not read while one hangs")
				}
				return srv.ReadLivePanes(ctx)
			}
			defer close(liveRead)
			return srv.ReadLivePanes(context.Background()) // no deadline here, so a loaded machine can't drop these panes
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		tm.refresh(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second): // a failure cap
		t.Fatal("refresh never returned: a hung member has no deadline")
	}

	got, err := tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship"}) {
		t.Errorf("panes = %v, %v; want the live member's kept and no error", shipsOf(got), err)
	}
}
