package sessionhost

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// u2Rig is one real tmux server with a one-pane session the test can read and write through Ops.
type u2Rig struct {
	t    *testing.T
	ctx  context.Context
	tmux string
	sock string
	pane PaneID
}

func newU2Rig(t *testing.T) (*u2Rig, Ops) {
	t.Helper()
	tmux := needTmux(t)
	dir, sock := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	o := Open(dir)
	pane, err := o.StartSession(ctx, SessionSpec{Name: "ship", Dir: t.TempDir(), Options: [][2]string{{"name", "ship"}}, Argv: []string{"sleep", "300"}})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	return &u2Rig{t: t, ctx: ctx, tmux: tmux, sock: sock, pane: pane}, o
}

func (r *u2Rig) windowSizeOption() string {
	r.t.Helper()
	out, err := exec.Command(r.tmux, "-S", r.sock, "show-options", "-wqv", "-t", string(r.pane), "window-size").CombinedOutput()
	if err != nil {
		r.t.Fatalf("show-options: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *u2Rig) tmuxRun(args ...string) {
	r.t.Helper()
	if out, err := exec.Command(r.tmux, append([]string{"-S", r.sock}, args...)...).CombinedOutput(); err != nil {
		r.t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
}

// OpenAt and StartAt on one socket are one tmux server and, in StartAt, one control connection that Run connects once.
func TestOpenAtWritesShowInStartAtsSnapshotAfterOneRun(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	host, shared := StartAt(tmux, sock)
	if shared == nil {
		t.Fatal("StartAt gave no *Host for the code that still takes one")
	}
	done := make(chan struct{})
	go func() { host.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	select {
	case <-host.Ready():
	case <-ctx.Done():
		t.Fatal("the host never read the sessions")
	}
	select {
	case <-shared.Ready():
	default:
		t.Error("the *Host is not ready after the SessionHost's one Run: it has a connection of its own")
	}

	ops := OpenAt(tmux, sock)
	if _, err := ops.StartSession(ctx, SessionSpec{Name: "ship", Dir: t.TempDir(), Options: [][2]string{{"name", "ship"}}, Argv: []string{"sleep", "300"}}); err != nil {
		t.Fatalf("StartSession through OpenAt: %v", err)
	}
	if err := ops.SetOptions(ctx, SessionTarget("ship"), []Option{{Name: "title", Value: "via OpenAt"}}); err != nil {
		t.Fatalf("SetOptions through OpenAt: %v", err)
	}
	if err := host.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	snap, _ := host.Snapshot()
	if len(snap) != 1 || snap[0].Options["title"] != "via OpenAt" {
		t.Errorf("Snapshot after Sync = %+v, want the ship with the title written through OpenAt", snap)
	}
	if got := titles(shared)["ship"]; got != "via OpenAt" {
		t.Errorf("the *Host sees title %q, want %q: it is not the SessionHost's own host", got, "via OpenAt")
	}
}

// Grow only grows, and RestoreSize gives back the window's own window-size as well as its size.
func TestRestoreSizePutsBackTheWindowsOwnWindowSize(t *testing.T) {
	t.Parallel()
	r, ops := newU2Rig(t)
	base, memo, err := ops.Grow(r.ctx, r.pane, 1, 1)
	if err != nil || memo.Grown || memo.Before != base {
		t.Fatalf("Grow(1, 1) = %+v, %+v, %v; want the current size back and nothing grown", base, memo, err)
	}
	want := Size{base.Cols + 20, base.Rows + 10}
	for _, own := range []string{"largest", ""} {
		if own != "" {
			r.tmuxRun("set-option", "-w", "-t", string(r.pane), "window-size", own)
		} else {
			r.tmuxRun("set-option", "-wu", "-t", string(r.pane), "window-size")
		}
		took, memo, err := ops.Grow(r.ctx, r.pane, want.Cols, want.Rows)
		if err != nil || took != want || !memo.Grown || memo.Before != base {
			t.Fatalf("own %q: Grow = %+v, %+v, %v; want %+v grown from %+v", own, took, memo, err, want, base)
		}
		if got, err := ops.RestoreSize(r.ctx, r.pane, memo); err != nil || got != base {
			t.Errorf("own %q: RestoreSize = %+v, %v; want %+v", own, got, err, base)
		}
		if got := r.windowSizeOption(); got != own {
			t.Errorf("window-size after RestoreSize = %q, want %q", got, own)
		}
	}
}

// A ship's state is the pane's value: it is read back through the snapshot even when the session holds one of the same name.
func TestStateWrittenToThePaneWinsOverTheSessionsInTheSnapshot(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, _ := tmuxRig(t, tmux)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	host := Start(dir)
	done := make(chan struct{})
	go func() { host.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	select {
	case <-host.Ready():
	case <-ctx.Done():
		t.Fatal("the host never read the sessions")
	}
	pane, err := host.StartSession(ctx, SessionSpec{Name: "ship", Dir: t.TempDir(), Options: [][2]string{{"name", "ship"}, {"state", "idle"}}, Argv: []string{"sleep", "300"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.SetOptions(ctx, PaneTarget(pane), StateOptions("stop", false, "needs_you")); err != nil {
		t.Fatalf("SetOptions on the pane: %v", err)
	}
	if err := host.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	snap, _ := host.Snapshot()
	if len(snap) != 1 || snap[0].State != "needs_you" || snap[0].Reason != "stop" {
		t.Errorf("Snapshot = %+v, want state needs_you and reason stop, over the session's idle", snap)
	}
}
