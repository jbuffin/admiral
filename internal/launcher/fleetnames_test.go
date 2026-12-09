package launcher

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// viewFleets is a Fleets that only has rows to show.
type viewFleets struct {
	rows []sessionhost.Session
	lost map[string]bool
}

func (viewFleets) Ensure(context.Context, string) error { return nil }
func (v viewFleets) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return v.rows, v.lost
}
func (v viewFleets) SocketsOf(name string) []string {
	var out []string
	for _, r := range v.rows {
		if r.Name == name {
			out = append(out, r.Socket)
		}
	}
	return out
}

// allBut holds every session name but those of the free names, as another station's ships do.
func allBut(free ...string) func() map[string]bool {
	held := map[string]bool{}
	for _, n := range names {
		held[Slug(n)] = true
	}
	for _, n := range free {
		delete(held, Slug(n))
	}
	return func() map[string]bool { return held }
}

func TestANameAnyFleetsServerHoldsIsNotPicked(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	row := func(name, sock string) sessionhost.Session {
		return sessionhost.Session{Name: Slug(name), Socket: sock, Options: map[string]string{"name": name}}
	}
	for what, view := range map[string]viewFleets{
		"live on another fleet's server": {rows: []sessionhost.Session{row(names[7], "/h/tmux/b.sock")}},
		"held for a lost server":         {rows: []sessionhost.Session{row(names[7], "/h/tmux/b.sock")}, lost: map[string]bool{"/h/tmux/b.sock": true}},
	} {
		home := t.TempDir()
		l := &Launcher{Tmux: tmux, Socket: filepath.Join(home, "tmux.sock"), Home: home, Elsewhere: allBut(names[7]), Fleets: view}

		got, err := l.pickName()

		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got == names[7] {
			t.Errorf("%s: picked %q, which that row holds", what, got)
		}
	}
}

func TestTwoLaunchesRacingForOneNameIntoTwoFleetsGetDifferentNames(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "fn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		socks, _ := filepath.Glob(filepath.Join(home, "tmux", "*.sock"))
		for _, sock := range append(socks, filepath.Join(home, "tmux.sock")) {
			_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		}
		_ = os.RemoveAll(home)
	})
	fake := tmuxtest.New(t, home)
	exe := filepath.Join(home, "fake-claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "src")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dock := config.Harness{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}}
	cfg := &config.Config{Fleets: []config.Fleet{
		{Key: "work", Name: "Work", SearchRoots: []string{dir}, Harnesses: []config.Harness{dock}},
		{Key: "home", Name: "Home", SearchRoots: []string{dir}, Harnesses: []config.Harness{dock}}}}
	station := filepath.Join(home, "tmux.sock")
	host := sessionhost.New(fake.Path, station)
	set := sessionhost.NewSet(fake.Path, home, host)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	// The set is ready only once the station is.
	go host.Run(ctx)
	go set.Run(ctx, nil)
	select {
	case <-set.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the set never became ready")
	}
	work := filepath.Join(home, "tmux", "work.sock")
	if err := set.Ensure(ctx, work); err != nil {
		t.Fatal(err)
	}
	l := &Launcher{Tmux: fake.Path, Socket: station, Home: home, Fleets: set, EnsureTimeout: time.Hour,
		Elsewhere: allBut(names[7]), Config: func() *config.Config { return cfg }}
	launch := func(fleet string) (<-chan string, <-chan error) {
		session, failed := make(chan string, 1), make(chan error, 1)
		go func() {
			got, err := l.Launch(Request{Fleet: fleet, Harness: "claude", Dir: dir, Skill: Skill{Kind: "none"}})
			if err != nil {
				failed <- err
				return
			}
			session <- got.Session
		}()
		return session, failed
	}
	fake.Hang(work)
	first, firstFailed := launch("work")
	// The launch either reaches the hung server or returns; the deadline only bounds a failing run.
	tick, deadline := time.NewTicker(5*time.Millisecond), time.After(10*time.Second)
	defer tick.Stop()
	for !fake.Blocked(work) && len(first)+len(firstFailed) == 0 {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("work's server was never reached")
		}
	}

	second, secondFailed := launch("home")

	var b string
	select {
	case b = <-second:
	case err := <-secondFailed:
		t.Fatal("the launch into home:", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the launch into home waited on work's hung server")
	}
	if len(first)+len(firstFailed) > 0 {
		t.Error("the launch into work returned while work's server hung")
	}
	fake.Release(work)
	select {
	case a := <-first:
		if a == b {
			t.Errorf("both launches took the name %s", a)
		}
	case err := <-firstFailed:
		t.Fatal("the launch into work:", err)
	}
}
