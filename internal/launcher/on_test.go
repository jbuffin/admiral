package launcher

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestOnIsACopyOnAnotherSocketAndLeavesTheOriginal(t *testing.T) {
	t.Parallel()
	l := &Launcher{Tmux: "tmux", Socket: "/home/tmux.sock", Home: "/home", Port: "7777"}

	on := l.On("/home/tmux/work.sock")

	if on == l {
		t.Fatal("On returned the launcher itself: a ship's socket must not change the station launcher")
	}
	if on.Socket != "/home/tmux/work.sock" || l.Socket != "/home/tmux.sock" {
		t.Errorf("sockets = %q (copy) and %q (original), want the ship's and the station's", on.Socket, l.Socket)
	}
	if on.Tmux != l.Tmux || on.Home != l.Home || on.Port != l.Port {
		t.Errorf("the copy lost the launcher's own settings: %+v", on)
	}
}

func TestACopyOnAnotherSocketSharesTheOriginalsLock(t *testing.T) {
	t.Parallel()
	// The lock is per server, so only copies on one socket share it: a hung server holds no other's crew.
	l := &Launcher{Socket: "/a.sock"}
	copies := map[string]*Launcher{"a copy": l.On("/a.sock"), "a copy of a copy": l.On("/b.sock").On("/a.sock")}
	l.crewLock().Lock()
	defer l.crewLock().Unlock()
	for name, c := range copies {
		if c.crewLock().TryLock() {
			c.crewLock().Unlock()
			t.Errorf("%s has its own lock, so two writes of one ship's option can overlap", name)
		}
	}
	if other := l.On("/b.sock").crewLock(); !other.TryLock() {
		t.Error("a copy on another server waits on this one's lock")
	} else {
		other.Unlock()
	}
}

func TestTwoCrewClosesOnOneShipBothKeepTheirTranscripts(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "cc")
	sock := filepath.Join(dir, "m.sock")
	run := func(args ...string) string {
		out, err := exec.Command(tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).Output()
		if err != nil {
			t.Fatalf("tmux %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "alpha", "sleep", "600")
	boats := []string{"one", "two"}
	var crew []sessionhost.Crew
	for _, name := range boats {
		window := run("new-window", "-d", "-P", "-F", "#{window_id}", "-t", "=alpha:", "-n", name, "sleep", "600")
		pane := run("display-message", "-p", "-t", window, "#{pane_id}")
		crew = append(crew, sessionhost.Crew{Session: "alpha", Name: name, Harness: "claude", WindowID: window, PaneID: pane, Transcript: "/t/" + name + ".jsonl"})
	}
	base := &Launcher{Tmux: tmux, Ops: sessionhost.OpenAt(tmux, sock)}

	var wg sync.WaitGroup
	for _, boat := range crew {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A copy per request, as the crew close route makes one.
			if err := base.On(sock).CloseCrew(context.Background(), boat); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	kept := run("show-options", "-v", "-t", "=alpha:", sessionhost.Prefix+sessionhost.OptClosedCrew)
	var paths []string
	for _, b := range sessionhost.ParseClosed(kept) {
		paths = append(paths, b.Path)
	}
	for _, name := range boats {
		if !slices.Contains(paths, "/t/"+name+".jsonl") {
			t.Errorf("closed crew = %q, want boat %s's transcript too", kept, name)
		}
	}
}
