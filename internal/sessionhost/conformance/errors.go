package conformance

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func errorCases(t *testing.T, factory Factory, bot string) {
	t.Run("Sync before Run has connected is ErrHostUnavailable", func(t *testing.T) {
		t.Parallel()
		r, _ := idleRig(t, factory, bot)
		if err := r.h.Sync(r.ctx); !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("Sync before Run = %v, want ErrHostUnavailable", err)
		}
		select {
		case <-r.h.Ready():
			t.Error("Ready is closed before Run")
		default:
		}
		if r.h.Known() {
			t.Error("Known() = true before Run")
		}
	})

	sub(t, "Sync after the connection is lost is ErrHostUnavailable until it is back", factory, bot, func(t *testing.T, r *rig) {
		ev := r.subscribe()
		s := r.startShip("drop", false)
		r.mustSession(s.name)
		r.crash()
		r.expect(ev, "Reset", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Reset })
		// The host may already be back; either way Sync and the snapshot have to agree.
		err := r.h.Sync(r.ctx)
		_, lost := r.h.Snapshot()
		switch {
		case err == nil && len(lost) > 0:
			t.Error("Sync succeeded while the snapshot says the connection is lost")
		case err != nil && !errors.Is(err, sessionhost.ErrHostUnavailable):
			t.Errorf("Sync after the host was lost = %v, want ErrHostUnavailable", err)
		}
	})

	sub(t, "a missing session is ErrNoSession", factory, bot, func(t *testing.T, r *rig) {
		if _, err := r.h.ReadSession(r.ctx, "nobody"); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("ReadSession of a missing session = %v, want ErrNoSession", err)
		}
		if err := r.h.KillSession(r.ctx, "nobody"); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("KillSession of a missing session = %v, want ErrNoSession", err)
		}
		_, err := r.h.StartPane(r.ctx, "nobody", sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Env: clientEnv(), Command: []string{r.bot, r.t.TempDir() + "/gate"}})
		if !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("StartPane in a missing session = %v, want ErrNoSession", err)
		}
		s := r.startShip("twice", false)
		if err := r.h.KillSession(r.ctx, s.name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
		if err := r.h.KillSession(r.ctx, s.name); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("a second KillSession = %v, want ErrNoSession", err)
		}
	})

	sub(t, "ReadSession gives the session's options", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("read", false, [2]string{"title", "hello"})
		got, err := r.h.ReadSession(r.ctx, s.name)
		if err != nil {
			t.Fatalf("ReadSession: %v", err)
		}
		if got.Name != s.name || got.Options["title"] != "hello" {
			t.Errorf("ReadSession = name %q title %q, want %q and hello", got.Name, got.Options["title"], s.name)
		}
	})

	sub(t, "a killed pane is ErrPaneGone", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("pg", false)
		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Env: clientEnv(), Command: []string{r.bot, s.gate}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		if err := r.h.KillPane(r.ctx, boat); err != nil {
			t.Fatalf("KillPane: %v", err)
		}
		if err := r.h.KillPane(r.ctx, boat); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("a second KillPane = %v, want ErrPaneGone", err)
		}
	})

	sub(t, "reads of a missing pane are ErrPaneGone, and the harness of a missing session is ErrNoSession", factory, bot, func(t *testing.T, r *rig) {
		gone := r.missing(r.startShip("reads", false).pane)
		if _, err := r.h.ReadPanePID(r.ctx, gone); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("ReadPanePID of a missing pane = %v, want ErrPaneGone", err)
		}
		if _, err := r.h.ReadPaneStartCommand(r.ctx, gone); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("ReadPaneStartCommand of a missing pane = %v, want ErrPaneGone", err)
		}
		if err := r.h.EndHarness(r.ctx, "nobody", "why", time.Second); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("EndHarness of a missing session = %v, want ErrNoSession", err)
		}
		s := r.startShip("here", false)
		if pid, err := r.h.ReadPanePID(r.ctx, s.pane); err != nil || pid <= 1 {
			t.Errorf("ReadPanePID of a live pane = %d, %v", pid, err)
		}
	})

	sub(t, "HasSession tells a missing session from an unavailable host", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("has", false)
		if ok, err := r.h.HasSession(r.ctx, s.name); err != nil || !ok {
			t.Errorf("HasSession of a live session = %v, %v", ok, err)
		}
		if ok, err := r.h.HasSession(r.ctx, "nobody"); err != nil || ok {
			t.Errorf("HasSession of a missing session = %v, %v; want false and no error", ok, err)
		}
	})

	sub(t, "StartPane without the client's PATH is refused", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("nopath", false)
		_, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Command: []string{r.bot, s.gate}})
		if err == nil {
			t.Error("StartPane with no Env[PATH] succeeded")
		}
	})

	sub(t, "ResetSize and Resize give back the size the window took", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("size", false)
		got, err := r.h.Resize(r.ctx, s.pane, 100, 30)
		if err != nil || got != (sessionhost.Size{Cols: 100, Rows: 30}) {
			t.Errorf("Resize(100, 30) = %+v, %v", got, err)
		}
		if _, err := r.h.ResetSize(r.ctx, s.pane); err != nil {
			t.Errorf("ResetSize: %v", err)
		}
		if _, err := r.h.ResetSize(r.ctx, r.missing(s.pane)); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("ResetSize of a missing pane = %v, want ErrPaneGone", err)
		}
	})
}

// missing spells a pane that does not exist on the server of one that does.
func (r *rig) missing(live sessionhost.PaneID) sessionhost.PaneID {
	r.t.Helper()
	if r.goneFrom != nil {
		return r.goneFrom(live)
	}
	_, socket, _ := strings.Cut(string(live), "@")
	id, err := sessionhost.PaneAt(socket, "%999")
	if err != nil {
		r.t.Fatalf("PaneAt: %v", err)
	}
	return id
}
