package conformance

import (
	"errors"
	"testing"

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
		case err == nil && lost:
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
		_, err := r.h.StartPane(r.ctx, "nobody", sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Command: []string{r.bot, r.t.TempDir() + "/gate"}})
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
		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Command: []string{r.bot, s.gate}})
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
}
