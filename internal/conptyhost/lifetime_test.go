// What a host owes the machine it runs on: it starts what a launch asks for, with what the launch gives, and leaves nothing behind.
package conptyhost_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

func TestASessionNamingAFleetStartsOnTheOneServer(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := running(t, ctx, client(t, newServing(t).dial))
	_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Fleet: "alpha", Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}})
	if err != nil {
		t.Fatalf("StartSession with a fleet: %v", err)
	}
	if err := h.SyncSession(ctx, "ship"); err != nil {
		t.Fatalf("SyncSession: %v", err)
	}
	if _, ok := row(h, "ship"); !ok {
		t.Error("the fleet's session is not in the snapshot")
	}
}

func TestAPaneGetsNoVariableFromTheHostsEnvironment(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	t.Setenv("ADMIRAL_PANE", "the-hosts-own")
	h := running(t, ctx, client(t, newServing(t).dial))
	events, cancel := h.Subscribe()
	defer cancel()
	// The gate is already written, so the program records what it has and exits at once.
	dir := t.TempDir()
	gate, record := filepath.Join(dir, "gate"), filepath.Join(dir, "record")
	if err := os.WriteFile(gate, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{bot, gate, record}, Anchor: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	await(t, ctx, events, "death of the pane", func(e sessionhost.Event) bool { return e.Kind == sessionhost.PaneDied })
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	// Its socket, then its pane id: the pane's own, never the host's.
	if string(got) != "\n%1\n" {
		t.Errorf("the pane read %q from an environment it was not given", got)
	}
}

func TestClosingTheHostEndsEveryProgramItStarted(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	dir := t.TempDir()
	host := conptyhost.NewPlain("host-version")
	t.Cleanup(host.Close)
	h := client(t, func(context.Context) (net.Conn, error) {
		c, server := net.Pipe()
		go host.ServeConn(context.Background(), server)
		return c, nil
	})
	argv := []string{bot, filepath.Join(dir, "gate")}
	ship, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Dir: dir, Argv: argv})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	boat, err := h.StartPane(ctx, "ship", sessionhost.PaneSpec{Name: "boat", Dir: dir, Command: argv, Env: map[string]string{"PATH": os.Getenv("PATH")}})
	if err != nil {
		t.Fatalf("StartPane: %v", err)
	}
	var pids []int
	for _, pane := range []sessionhost.PaneID{ship, boat} {
		pid, err := h.ReadPanePID(ctx, pane)
		if err != nil {
			t.Fatalf("ReadPanePID: %v", err)
		}
		pids = append(pids, pid)
	}
	host.Close()
	for _, pid := range pids {
		if childproc.Alive(pid) {
			t.Errorf("process %d outlived the host", pid)
		}
	}
}

func TestASessionBiggerThanAFrameReachesTheWatcher(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s := newServing(t)
	watcher := running(t, ctx, client(t, s.dial))
	writer := client(t, s.dial)
	start(t, ctx, writer, bot, "ship")
	// JSON writes each < as six bytes, so these together pass 1 MiB.
	value := strings.Repeat("<", wideValue)
	options := []string{"title", "url", "link", "issues", "panel", "resources", "prs", "reviewing", "skill", "source",
		"order", "branch", "model", "round", "via", "scout", "commitment", "routine", "drafting", "dir"}
	for _, o := range options {
		setOption(t, ctx, writer, "ship", o, value)
	}
	for _, h := range []sessionhost.SessionHost{watcher, running(t, ctx, client(t, s.dial))} {
		if err := h.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		if got, _ := row(h, "ship"); got.Options["title"] != value || got.Options["dir"] != value {
			t.Errorf("the row has %d and %d bytes of title and dir, want %d", len(got.Options["title"]), len(got.Options["dir"]), wideValue)
		}
	}
}
