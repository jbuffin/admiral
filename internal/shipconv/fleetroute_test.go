package shipconv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

// fleetView is a view whose one ship runs on a Fleet tmux server; the service's own station socket holds nothing.
type fleetView struct {
	sessionhost.Servers
	rows []sessionhost.Session
}

func (v fleetView) Sessions() []sessionhost.Session { return v.rows }

// rowsHost lists fixed rows to the ships service, their pane ids spelled as the host's.
type rowsHost struct {
	sessionhost.SessionHost
	rows []sessionhost.Session
}

func (h rowsHost) Snapshot() ([]sessionhost.Session, map[string]bool) { return h.rows, nil }

type fleetRig struct {
	svc                *Service
	tmux, sock         string
	shipPane, crewPane string
}

func (r *fleetRig) tmuxRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(r.tmux, append([]string{"-f", "/dev/null", "-S", r.sock}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *fleetRig) paneID(t *testing.T, pane string) string {
	t.Helper()
	id, err := sessionhost.PaneAt(r.sock, pane)
	if err != nil {
		t.Fatal(err)
	}
	return string(id)
}

func newFleetRig(t *testing.T) *fleetRig {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home, err := os.MkdirTemp("/tmp", "sc")
	if err != nil {
		t.Fatal(err)
	}
	r := &fleetRig{tmux: tmux, sock: filepath.Join(home, "a.sock")}
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", r.sock, "kill-server").Run()
		_ = os.RemoveAll(home)
	})
	srv := sessionhost.NewServer(tmux, r.sock)
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: home, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"fleet", "work"}, {"harness", "codex"}}}
	if err := srv.StartSession(spec); err != nil {
		t.Fatal(err)
	}
	if err := srv.StartCrew(sessionhost.CrewSpec{Session: "alpha", Name: "scout", Harness: "claude", Dir: home, Command: []string{"cat"}}); err != nil {
		t.Fatal(err)
	}
	r.shipPane = r.tmuxRun(t, "display-message", "-p", "-t", "=alpha:^", "#{pane_id}")
	panes := strings.Fields(r.tmuxRun(t, "list-panes", "-a", "-F", "#{pane_id}"))
	for _, p := range panes {
		if p != r.shipPane {
			r.crewPane = p
		}
	}
	r.tmuxRun(t, "set", "-p", "-t", r.shipPane, "@admiral-transcript", "/x/a.jsonl")
	r.tmuxRun(t, "set", "-p", "-t", r.shipPane, "@admiral-codex-socket", "/x/codex.sock")
	r.tmuxRun(t, "set", "-p", "-t", r.crewPane, "@admiral-crew-transcript", "/x/scout.jsonl")

	row := sessionhost.Session{Name: "alpha", Socket: r.sock, PaneID: r.shipPane, Options: map[string]string{"name": "alpha", "fleet": "work", "harness": "codex"},
		Crew: []sessionhost.Crew{{Session: "alpha", Name: "scout", Harness: "claude", PaneID: r.crewPane}}}
	station := sessionhost.New(tmux, filepath.Join(home, "station.sock"))
	view := fleetView{Servers: sessionhost.StationOnly(station), rows: []sessionhost.Session{row}}
	host, _ := sessionhost.StartAt(tmux, filepath.Join(home, "station.sock"))
	listed := row
	listed.PaneID = r.paneID(t, r.shipPane)
	listed.Crew = []sessionhost.Crew{row.Crew[0]}
	listed.Crew[0].PaneID = r.paneID(t, r.crewPane)
	r.svc = &Service{
		Ships:   &ships.Service{Host: rowsHost{SessionHost: host, rows: []sessionhost.Session{listed}}},
		Tmux:    tmux,
		Socket:  filepath.Join(home, "station.sock"),
		Servers: view,
		home:    func(_, _ string) (string, bool) { return "/cfg", true },
	}
	return r
}

func TestAFleetShipsTranscriptOptionIsReadFromItsOwnServer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)

	raw, startCmd, _, ok := r.svc.optionOf(ships.Ship{Session: "alpha", Fleet: "work", Harness: "codex"})

	if !ok || raw != "/x/a.jsonl" || startCmd == "" {
		t.Errorf("optionOf = %q, %q, %v; want the transcript and start command read on the fleet server's pane", raw, startCmd, ok)
	}
}

func TestAFleetCodexShipsLiveSocketIsReadFromItsOwnServer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)

	sock, startCmd := r.svc.socketOf(ships.Ship{Session: "alpha", Harness: "codex"})

	if sock != "/x/codex.sock" || startCmd == "" {
		t.Errorf("socketOf = %q, %q; want the pane's codex socket and start command read on the fleet server", sock, startCmd)
	}
}

func TestAFleetShipsCrewTranscriptIsReadFromItsOwnServer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)

	boat, _, ok := r.svc.crewOf(ships.Ship{Session: "alpha", Fleet: "work", Harness: "codex"}, "scout")

	if !ok || boat.Transcript != "/x/scout.jsonl" {
		t.Errorf("crewOf = %q, ok %v; want the boat found in the merged view with its transcript read on the fleet server", boat.Transcript, ok)
	}
}

func TestACrewTranscriptIsReadOnTheServerItsPaneIDNames(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	// The first row of the name is on another server than the boat's pane.
	view := r.svc.Servers.(fleetView)
	view.rows = []sessionhost.Session{{Name: "alpha", Socket: r.svc.Socket}}
	r.svc.Servers = view

	boat, _, ok := r.svc.crewOf(ships.Ship{Session: "alpha", Fleet: "work", Harness: "codex"}, "scout")

	if !ok || boat.Transcript != "/x/scout.jsonl" {
		t.Errorf("crewOf = %q, ok %v; want the transcript read on the pane's own server", boat.Transcript, ok)
	}
}
