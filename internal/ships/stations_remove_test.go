package ships

// A ship launched from a station that was removed belongs only to the fleet it is docked in.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func crossedRigShip(t *testing.T) *wakeRig {
	t.Helper()
	r := newWakeRig(t, 0)
	r.s.StationID = hereID
	r.mustLaunch(t, func(q *launcher.Request) {
		q.Name, q.Session, q.LaunchingStation, q.LaunchingFleet = "Saltpaw", "saltpaw", thereID, "alpha"
	})
	return r
}

func launching(t *testing.T, sh Ship) [2]any {
	t.Helper()
	j := shipJSON(t, sh)
	return [2]any{j["launching_station"], j["launching_fleet"]}
}

var (
	takenOver = [2]any{nil, nil}
	crossed   = [2]any{thereID, "alpha"}
)

func TestRemovingTheLaunchingStationLeavesTheShipToItsDockedFleet(t *testing.T) {
	t.Parallel()
	r := crossedRigShip(t)
	carries := func() (found int) {
		for _, option := range r.options(t, "saltpaw") {
			if option == thereID || option == "alpha" {
				found++
			}
		}
		return found
	}
	if carries() != 2 {
		t.Fatalf("session options %v lack the launching station and fleet", r.options(t, "saltpaw"))
	}

	if err := r.s.ClearLaunchingFleet(thereID); err != nil {
		t.Fatal(err)
	}

	listed := r.s.List()
	if len(listed) != 1 {
		t.Fatalf("ships = %+v, want the one ship", listed)
	}
	if got := launching(t, listed[0]); got != takenOver || listed[0].Fleet != "work" {
		t.Errorf("ship is in fleet %q, launched from %v, want work and nowhere else", listed[0].Fleet, got)
	}
	if carries() != 0 {
		t.Errorf("session options %v still carry the launching station or fleet", r.options(t, "saltpaw"))
	}
	if rec := r.storedRecord(t, listed[0]); rec.LaunchingStation != "" || rec.LaunchingFleet != "" {
		t.Errorf("the launch record keeps %q / %q", rec.LaunchingStation, rec.LaunchingFleet)
	}
	restarted := r.restarted()
	if err := restarted.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := restarted.List(); len(again) != 1 || launching(t, again[0]) != takenOver {
		t.Errorf("ships after a restart = %+v, want the one ship, launched from nowhere else", again)
	}
}

func TestAMooredShipOfARemovedStationWakesIntoItsDockedFleetAlone(t *testing.T) {
	t.Parallel()
	r := crossedRigShip(t)
	r.exitAndMoor(t)
	r.kill(t, "saltpaw")

	if err := r.s.ClearLaunchingFleet(thereID); err != nil {
		t.Fatal(err)
	}

	woken, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	if got := launching(t, woken); got != takenOver {
		t.Errorf("woken ship is launched from %v, want from nowhere else", got)
	}
}

func TestOnlyAShipOfAStationNoLongerPairedIsTakenOver(t *testing.T) {
	t.Parallel()
	r := crossedRigShip(t)
	paired := true
	r.s.IsPaired = func(station string) bool { return paired }

	r.s.StationShipsChanged()

	if got := launching(t, r.s.List()[0]); got != crossed {
		t.Fatalf("with its station paired and unreachable, the ship is launched from %v, want %v", got, crossed)
	}
	paired = false
	r.s.StationShipsChanged()
	if got := launching(t, r.s.List()[0]); got != takenOver {
		t.Errorf("with its station gone, the ship is launched from %v, want from nowhere else", got)
	}
}

func TestARemovalMissedWhileAdmiralWasDownAppliesAtStart(t *testing.T) {
	t.Parallel()
	r := crossedRigShip(t)
	restarted := r.restarted()
	restarted.StationID, restarted.IsPaired = hereID, func(string) bool { return false }
	tmuxtest.Go(t, restarted.Run)

	waitUntil(t, "the ship to be taken over", func() bool {
		listed := restarted.List()
		return len(listed) == 1 && launching(t, listed[0]) == takenOver
	})
}

func TestARePairedStationDoesNotReadTheShipsItHadBeforeItsRemoval(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.s.StationOf, f.s.StationID = testStationOf, hereID
	dir := filepath.Join(f.home, "outcomes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := `{"v":1,"ts":"2026-11-01T10:00:00Z","ship":"far","event":"launched","fleet":"work","launching_station":"` + thereID + `","launching_fleet":"alpha"}
{"v":1,"ts":"2026-11-01T10:02:00Z","ship":"far","event":"ended","exit_code":0}
`
	if err := os.WriteFile(filepath.Join(dir, "2026-11.jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		req := httptest.NewRequest("GET", "/api/outcomes", nil)
		req.Header.Set("X-Test-Station", thereID)
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		var body struct{ Outcomes []json.RawMessage }
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("GET /api/outcomes = %d %s", rec.Code, rec.Body)
		}
		out, _ := json.Marshal(body.Outcomes)
		return string(out)
	}
	if got := read(); !strings.Contains(got, `"far"`) {
		t.Fatalf("before the removal the station reads %s, want its ship's records", got)
	}

	if err := f.s.ClearLaunchingFleet(thereID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	after := `{"v":1,"ts":"` + now.Format(time.RFC3339) + `","ship":"later","event":"launched","fleet":"work","launching_station":"` + thereID + `","launching_fleet":"alpha"}
`
	log, err := os.OpenFile(filepath.Join(dir, now.Format("2006-01")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.WriteString(after); err != nil || log.Close() != nil {
		t.Fatal(err)
	}
	got := read()
	if strings.Contains(got, `"far"`) {
		t.Errorf("after the removal the station reads %s, want none of the old ship's records", got)
	}
	if !strings.Contains(got, `"later"`) {
		t.Errorf("paired again, the station reads %s, want the ship it launched since", got)
	}
}

// Nothing tells the service the stations changed: the launch itself has to notice.
func TestStationGroupALaunchThatEndsAfterItsStationIsRemovedIsTakenOver(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.StationID = hereID
	r.s.IsPaired = func(string) bool { return false }

	r.mustLaunch(t, func(q *launcher.Request) {
		q.Name, q.Session, q.LaunchingStation, q.LaunchingFleet = "Saltpaw", "saltpaw", thereID, "alpha"
	})

	if got := launching(t, r.s.List()[0]); got != takenOver {
		t.Errorf("the ship is launched from %v, want from nowhere else", got)
	}
}
