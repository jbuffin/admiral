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

// memberServer starts a tmux server on sock with one ship pane that has a statusline.
func memberServer(t *testing.T, tmux, sock, ship string) {
	t.Helper()
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
	err := sessionhost.NewServer(tmux, sock).StartSession(sessionhost.SessionSpec{Name: ship, Dir: filepath.Dir(sock),
		Argv: []string{"sleep", "600"}, Anchor: true,
		PaneOptions: [][2]string{{"statusline", `{"session_id":"` + ship + `"}`}, {"harness", "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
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
	home, err := os.MkdirTemp("/tmp", "ul")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	if err := os.Mkdir(filepath.Join(home, "tmux"), 0o700); err != nil {
		t.Fatal(err)
	}
	memberServer(t, tmux, filepath.Join(home, "tmux.sock"), "st-ship")
	memberServer(t, tmux, filepath.Join(home, "tmux", "fleet.sock"), "fleet-ship")
	tm := &Tmux{Host: sessionhost.Open(home, nil), Harness: func(string) string { return "claude" }}

	tm.refresh(context.Background())
	got, err := tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Fatalf("panes = %v, %v; want both members' ships", shipsOf(got), err)
	}

	// A server that hangs up on every call fails its read.
	l, err := net.Listen("unix", filepath.Join(home, "tmux", "broken.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	tm.refresh(context.Background())
	got, err = tm.ClaudePanes(context.Background())
	if err != nil || !slices.Equal(shipsOf(got), []string{"fleet-ship", "st-ship"}) {
		t.Errorf("with one member broken: panes = %v, %v; want the others' kept and no error", shipsOf(got), err)
	}
}

// deadlineHost records whether a pane read was given a deadline.
type deadlineHost struct {
	sessionhost.Ops
	within time.Duration
	has    bool
}

func (h *deadlineHost) ReadLivePanes(ctx context.Context) ([]sessionhost.LivePane, error) {
	at, has := ctx.Deadline()
	h.within, h.has = time.Until(at), has
	return nil, nil
}

func TestTheTicksPaneReadHasADeadline(t *testing.T) {
	t.Parallel()
	h := &deadlineHost{}
	(&Tmux{Host: h}).refresh(context.Background())
	if !h.has || h.within > readLimit {
		t.Errorf("deadline %v in %v; want one within %v, or a hung server stalls the loop", h.has, h.within, readLimit)
	}
}
