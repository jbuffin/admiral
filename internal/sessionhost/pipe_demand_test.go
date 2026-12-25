// What a server sees while no session host runs, and starting one on demand.
package sessionhost_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

func ready(t *testing.T, h sessionhost.SessionHost) {
	t.Helper()
	select {
	case <-h.Ready():
	case <-t.Context().Done():
		t.Fatal("the host was never read")
	}
}

func TestNoRunningHostReadsAsNoSessions(t *testing.T) {
	pipe := hosttest.New(t)
	h := pipe.Server(t)
	ready(t, h)
	rows, lost := h.Snapshot()
	if len(rows) != 0 || len(lost) != 0 || !h.Known() || !h.StationKnown() || !h.ReadFor("work") || !h.ReadAll() {
		t.Errorf("rows %v, lost %v, known %v, want known and empty", rows, lost, h.Known())
	}
	if has, err := h.HasSession(t.Context(), "gone"); has || err != nil {
		t.Errorf("HasSession = %v, %v, want no and no error", has, err)
	}
	if listed, err := h.ReadSessions(t.Context()); len(listed) != 0 || err != nil {
		t.Errorf("ReadSessions = %v, %v, want none", listed, err)
	}
	if err := h.Sync(t.Context()); err != nil {
		t.Errorf("Sync = %v", err)
	}
	if n := pipe.Starts(); n != 0 {
		t.Errorf("reading started %d hosts", n)
	}
}

func TestEnsureFleetStartsTheHostAndTheNextSessionIsListed(t *testing.T) {
	pipe := hosttest.New(t)
	h := pipe.Server(t)
	ready(t, h)
	if err := h.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatalf("EnsureFleet: %v", err)
	}
	startSleeper(t, h, "one")
	if err := h.Sync(t.Context()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if rows, _ := h.Snapshot(); len(rows) != 1 || rows[0].Name != "one" {
		t.Errorf("rows = %v, want one", rows)
	}
	if err := h.EnsureFleet(t.Context(), "work"); err != nil || pipe.Starts() != 1 {
		t.Errorf("a second EnsureFleet: %v, %d hosts", err, pipe.Starts())
	}
}

func TestAHostThatExitsReadsAsNoSessions(t *testing.T) {
	pipe := hosttest.New(t)
	h := pipe.Server(t)
	events, stop := h.Subscribe()
	defer stop()
	if err := h.EnsureFleet(t.Context(), "work"); err != nil {
		t.Fatalf("EnsureFleet: %v", err)
	}
	startSleeper(t, h, "one")
	if err := h.Sync(t.Context()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	pipe.Exit()
	for resumed := false; !resumed; {
		select {
		case ev := <-events:
			if ev.Kind == sessionhost.SessionRemoved {
				t.Fatalf("a lost host removed %s", ev.Session)
			}
			resumed = ev.Kind == sessionhost.Resumed
		case <-t.Context().Done():
			t.Fatal("the exit was never confirmed")
		}
	}
	if err := h.AwaitRead(t.Context(), "work"); err != nil || !h.Known() {
		t.Errorf("AwaitRead = %v, known %v", err, h.Known())
	}
	if rows, lost := h.Snapshot(); len(rows) != 0 || len(lost) != 0 {
		t.Errorf("rows %v, lost %v, want known and empty", rows, lost)
	}
	if err := h.EnsureFleet(t.Context(), "work"); err != nil || pipe.Starts() != 2 {
		t.Errorf("EnsureFleet after the exit: %v, %d hosts", err, pipe.Starts())
	}
}

// startSleeper starts a session that lasts until its host ends it.
func startSleeper(t *testing.T, ops sessionhost.Ops, name string) {
	t.Helper()
	bot := conformance.PaneBot(t)
	_, err := ops.StartSession(context.Background(), sessionhost.SessionSpec{Name: name, Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession(%q): %v", name, err)
	}
}
