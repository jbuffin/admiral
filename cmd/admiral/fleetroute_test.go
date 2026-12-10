package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type stubView struct {
	sessionhost.Servers
	lost       map[string]bool
	unreadable []string
}

func (v stubView) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, v.lost }
func (v stubView) Unreadable() []string                               { return v.unreadable }

// endingHost is a host whose EndHarness records the ship it was asked about and fails with err.
type endingHost struct {
	sessionhost.Ops
	asked *[]string
	err   error
}

func (h endingHost) EndHarness(_ context.Context, session, _ string, _ time.Duration) error {
	*h.asked = append(*h.asked, session)
	return h.err
}

func TestHostStateIsLostWhileAnyMemberIsLostAndNotOnceItIsGone(t *testing.T) {
	t.Parallel()
	one := stubView{lost: map[string]bool{"/h/tmux/a.sock": true}, unreadable: []string{"u1", "u2"}}
	lost, names := hostState(one)
	if !lost {
		t.Error("a lost member does not show as lost")
	}
	if !slices.Equal(names, []string{"u1", "u2"}) {
		t.Errorf("unreadable = %v, want the merged list [u1 u2]", names)
	}
	// A gone member leaves the snapshot's lost map, so no host is lost.
	if lost, _ := hostState(stubView{lost: map[string]bool{}}); lost {
		t.Error("with no member lost the cards still say the host is lost")
	}
}

func TestWallClockEnderAsksTheResolverForTheShipsServer(t *testing.T) {
	t.Parallel()
	boom := errors.New("no such ship")
	var asked []string
	err := wallClockEnderVia(endingHost{asked: &asked, err: boom})("alpha", 30)

	if !errors.Is(err, boom) {
		t.Errorf("ender = %v, want the resolver's error", err)
	}
	if !slices.Equal(asked, []string{"alpha"}) {
		t.Errorf("the resolver was asked for %v, want [alpha]", asked)
	}
}

func TestTitleSetterWritesOnTheShipsOwnServer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "ti")
	if err != nil {
		t.Fatal(err)
	}
	sock, err := sessionhost.FleetSocket(home, "work", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessionhost.EnsureTmuxDir(home); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(home)
	})
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: home, Argv: []string{"cat"}, Anchor: true, Options: [][2]string{{"name", "alpha"}}}
	if err := sessionhost.NewServer(tmux, sock).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	h, _ := sessionhost.StartAt(tmux, filepath.Join(home, "tmux.sock"))
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go h.Run(ctx)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never became ready")
	}
	if err := (&ships.Service{Host: h}).SetShipOptions(ctx, "alpha", map[string]string{"title": "Fix the bell"}); err != nil {
		t.Fatalf("titleSetter: %v", err)
	}

	out, _ := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "show-options", "-t", "=alpha:", "@admiral-title").CombinedOutput()
	if !strings.Contains(string(out), "Fix the bell") {
		t.Errorf("the title was not written on the ship's server: %q", out)
	}
}
