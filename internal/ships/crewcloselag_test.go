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

// startScout starts the boat scout of alpha and reads alpha again, so both are listed when it returns.
func (f *fleetFixture) startScout(t *testing.T, sock string) {
	t.Helper()
	if err := sessionhost.NewServer(f.tmux, sock).StartCrew(sessionhost.CrewSpec{Session: "alpha", Name: "scout", Harness: "claude", Dir: f.short, Command: []string{"cat"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Host.SyncSession(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if boats, _ := f.s.Crew("alpha"); len(boats) != 1 {
		t.Fatalf("alpha lists the boats %v after a read, want scout", boats)
	}
}

// counting is a host with one ship, saltpaw, and no boats, which counts the reads it is asked for.
type counting struct {
	sessionhost.SessionHost
	reads int
}

func (h *counting) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return []sessionhost.Session{{Name: "saltpaw", Options: map[string]string{"name": "Saltpaw"}}}, nil
}

func (h *counting) SyncSession(context.Context, string) error {
	h.reads++
	return nil
}

func TestClosingACrewBoatReadsTmuxOnlyForAListedShipAndAValidName(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		path  string
		reads int
	}{
		"unknown ship":        {path: "/api/ships/nobody/crew/scout/close"},
		"not a boat name":     {path: "/api/ships/saltpaw/crew/Scout_1/close"},
		"boat not listed yet": {path: "/api/ships/saltpaw/crew/scout/close", reads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := &counting{}
			s := &Service{Host: h}
			mux := http.NewServeMux()
			s.Routes(mux)
			rec := httptest.NewRecorder()

			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, nil))

			if rec.Code != http.StatusNotFound || h.reads != tc.reads {
				t.Errorf("close = %d %s after %d reads, want 404 after %d", rec.Code, rec.Body, h.reads, tc.reads)
			}
		})
	}
}

func TestClosingACrewBoatTheHostHasNotListedYet(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.s.Launcher.Ops = f.s.Host
	f.ship(t, a, "alpha")
	f.startScout(t, a)
	s := &Service{RiskAccepted: acceptAll, Host: &lagging{SessionHost: f.s.Host}, Launcher: f.s.Launcher, State: f.s.State, Hub: f.s.Hub}
	mux := http.NewServeMux()
	s.Routes(mux)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/crew/scout/close", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("close = %d %s, want 200", rec.Code, rec.Body)
	}
}
