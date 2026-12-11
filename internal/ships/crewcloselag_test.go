package ships

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// lagging is a host that has not listed the ship's crew until it is asked to read the ship again.
type lagging struct {
	sessionhost.SessionHost
	synced atomic.Bool
}

func (h *lagging) Snapshot() ([]sessionhost.Session, map[string]bool) {
	rows, lost := h.SessionHost.Snapshot()
	if !h.synced.Load() {
		rows = slices.Clone(rows)
		for i := range rows {
			rows[i].Crew = nil
		}
	}
	return rows, lost
}

func (h *lagging) SyncSession(ctx context.Context, name string) error {
	err := h.SessionHost.SyncSession(ctx, name)
	h.synced.Store(true)
	return err
}

func TestClosingACrewBoatTheHostHasNotListedYet(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.s.Launcher.Ops = f.s.Host
	f.ship(t, a, "alpha")
	f.isListed(t, "alpha")
	if err := sessionhost.NewServer(f.tmux, a).StartCrew(sessionhost.CrewSpec{Session: "alpha", Name: "scout", Harness: "claude", Dir: f.short, Command: []string{"cat"}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the crew boat to be listed", func() bool { l, _ := f.s.Crew("alpha"); return len(l) == 1 })
	s := &Service{Host: &lagging{SessionHost: f.s.Host}, Launcher: f.s.Launcher, State: f.s.State, Hub: f.s.Hub}
	mux := http.NewServeMux()
	s.Routes(mux)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/crew/scout/close", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("close = %d %s, want 200", rec.Code, rec.Body)
	}
}
