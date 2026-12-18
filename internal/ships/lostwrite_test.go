package ships

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

// lostStation lists alpha on fleet a and then loses the station, so a by-name write to alpha is refused.
func lostStation(t *testing.T) *fleetFixture {
	t.Helper()
	var deaf string
	f := newFleetFixture(t, func(short string) string {
		deaf = filepath.Join(short, "deaf")
		tmux, err := exec.LookPath("tmux")
		if err != nil {
			t.Fatal(err)
		}
		fake := filepath.Join(short, "faketmux")
		script := "#!/bin/sh\ncase \"$*\" in *\"" + filepath.Join(short, "tmux.sock") + "\"*) if [ -e \"" + deaf + "\" ]; then echo deaf >&2; exit 1; fi;; esac\nexec \"" + tmux + "\" \"$@\"\n"
		testexe.Write(t, fake, script)
		return fake
	})
	f.ship(t, f.fleetSock("a"), "alpha")
	// A station with no session sends no Reset, which is what is waited on below.
	f.ship(t, f.stationSock, "keel")
	// Sync reads every server before it returns, so the list is complete without a wait.
	if err := f.s.Host.Sync(f.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if _, ok := f.listed("alpha"); !ok {
		t.Fatal("alpha is not listed after Sync")
	}
	if err := os.WriteFile(deaf, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := f.s.Host.Subscribe()
	defer unsubscribe()
	f.tmuxOn(t, f.stationSock, "kill-server")
	// The host marks the station lost before it sends the Reset.
	for ev := range events {
		if ev.Kind == sessionhost.Reset && ev.Socket == f.stationSock {
			break
		}
	}
	if f.s.Host.StationKnown() {
		t.Fatal("the station is known after its Reset")
	}
	return f
}

func TestReturnQueuesAFleetShipWhileTheStationIsLost(t *testing.T) {
	t.Parallel()
	f := lostStation(t)

	rec := f.post("/api/ships/alpha/return")

	if rec.Code != http.StatusOK {
		t.Fatalf("return = %d %s, want 200", rec.Code, rec.Body)
	}
	if got := f.tmuxOn(t, f.fleetSock("a"), "show-options", "-t", "=alpha:", "@admiral-returning"); !strings.Contains(got, "queued") {
		t.Errorf("returning was not written on the ship's server: %q", got)
	}
}

func TestEndHarnessEndsAFleetShipWhileTheStationIsLost(t *testing.T) {
	t.Parallel()
	f := lostStation(t)

	if err := f.s.EndHarness(f.ctx, "alpha", "time limit", 5*time.Second); err != nil {
		t.Fatalf("EndHarness: %v", err)
	}

	if got := f.tmuxOn(t, f.fleetSock("a"), "display-message", "-p", "-t", "=alpha:", "#{pane_dead}"); strings.TrimSpace(got) != "1" {
		t.Errorf("pane_dead = %q, want 1", got)
	}
}

func TestClosingAFleetShipsCrewKeepsItsTranscriptWhileTheStationIsLost(t *testing.T) {
	t.Parallel()
	f := lostStation(t)
	sock := f.fleetSock("a")
	pane := strings.TrimSpace(f.tmuxOn(t, sock, "new-window", "-d", "-t", "=alpha:", "-P", "-F", "#{pane_id}", "cat"))
	boat := sessionhost.Crew{Session: "alpha", Name: "scout", Harness: "claude", PaneID: pane + "@" + sock, Transcript: "/x/scout.jsonl"}
	l := &launcher.Launcher{Ops: f.s.Host}

	if err := l.CloseCrew(f.ctx, boat); err != nil {
		t.Fatalf("CloseCrew: %v", err)
	}

	got := f.tmuxOn(t, sock, "show-options", "-qv", "-t", "=alpha:", sessionhost.Prefix+sessionhost.OptClosedCrew)
	closed := sessionhost.ParseClosed(strings.TrimSpace(got))
	if len(closed) != 1 || closed[0].Path != boat.Transcript {
		t.Errorf("closed crew = %q, want the boat's transcript kept on its ship's session", got)
	}
}
