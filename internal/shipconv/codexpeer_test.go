package shipconv

// Which live Codex clients may answer: the pane's process has to reach the client from the host.

import (
	"context"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/ships"
)

// pidHost is a host whose panes have the pids a test gives them.
type pidHost struct {
	rowsHost
	pids map[sessionhost.PaneID]int
}

func (h pidHost) ReadPanePID(_ context.Context, id sessionhost.PaneID) (int, error) {
	if pid, ok := h.pids[id]; ok {
		return pid, nil
	}
	return 0, sessionhost.ErrPaneGone
}

// panes gives ship "s" and its boat "mate" a pane each, with these pane processes; the fake servers run in this one.
func (f *fixture) panes(ship, mate int) {
	row := sessionhost.Session{Name: "s", PaneID: "%1"}
	f.svc.Ships = &ships.Service{Host: pidHost{rowsHost: rowsHost{SessionHost: fakehost.New(), rows: []sessionhost.Session{row}},
		pids: map[sessionhost.PaneID]int{"%1": ship, "%2": mate}}}
	if boat := f.svc.crew; boat != nil {
		f.svc.crew = func(sh ships.Ship, name string) (sessionhost.Crew, string, bool) {
			c, cfg, ok := boat(sh, name)
			c.PaneID = "%2"
			return c, cfg, ok
		}
	}
}

func TestLiveAShipsClientMayAnswerOnlyWhenItsServerIsInTheShipsPane(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pane int
		want bool
	}{
		"the server is in the pane": {os.Getpid(), true},
		"the pane is unknown":       {0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			fake := newLiveFake(t)
			f.liveShip(fake, false)
			f.panes(c.pane, 0)
			f.startLive()
			f.serving(fake)

			if may, live := f.svc.MayAnswer("s", ""); may != c.want || !live {
				t.Errorf("MayAnswer = %v, live %v; want %v of a live client", may, live, c.want)
			}
			if may, live := f.svc.MayAnswer("nobody", ""); may || live {
				t.Errorf("MayAnswer of an unknown ship = %v, live %v; want neither", may, live)
			}
		})
	}
}

func TestLiveACrewBoatsClientIsCheckedAgainstItsOwnPane(t *testing.T) {
	t.Parallel()
	f, _, boat := liveShipAndBoat(t, func(f *fixture) { f.panes(0, os.Getpid()) })
	f.servingBoat(boat)

	if may, live := f.svc.MayAnswer("s", "mate"); !may || !live {
		t.Errorf("the boat: MayAnswer = %v, live %v; want its live client to be allowed", may, live)
	}
	if may, live := f.svc.MayAnswer("s", ""); may || !live {
		t.Errorf("the ship: MayAnswer = %v, live %v; want its live client refused", may, live)
	}
}
