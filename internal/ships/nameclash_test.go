package ships

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// twinShips is a ship named twin on a fleet's server and on the station, both stopped at the end of a turn, so a writer
// that takes the first row would act on it.
func twinShips(t *testing.T) (f *fleetFixture, a string) {
	t.Helper()
	f = newFleetFixture(t)
	a = f.fleetSock("a")
	for _, sock := range []string{a, f.stationSock} {
		f.ship(t, sock, "twin")
		f.tmuxOn(t, sock, "set-option", "-p", "-t", "=twin:", "@admiral-state", "needs_you")
		f.tmuxOn(t, sock, "set-option", "-p", "-t", "=twin:", "@admiral-reason", "stop")
	}
	waitUntil(t, "twin to need you on both servers", func() bool {
		n := 0
		for _, row := range f.s.view().Sessions() {
			if row.Name == "twin" && row.IsShip() && row.State == "needs_you" && reasonOf(row) == "stop" {
				n++
			}
		}
		return n == 2
	})
	return f, a
}

func (f *fleetFixture) namesBothSockets(text, a string) bool {
	return strings.Contains(text, a) && strings.Contains(text, f.stationSock)
}

func (f *fleetFixture) wantClash(t *testing.T, what string, rec *httptest.ResponseRecorder, a string) {
	t.Helper()
	if rec.Code != http.StatusConflict || !f.namesBothSockets(rec.Body.String(), a) {
		t.Errorf("%s on a name on two servers = %d %s, want 409 naming both sockets", what, rec.Code, rec.Body)
	}
}

func (f *fleetFixture) notTyped(t *testing.T, a, text string) {
	t.Helper()
	for _, sock := range []string{a, f.stationSock} {
		if f.screenHas(t, sock, "twin", text) {
			t.Errorf("%q was typed on %s", text, sock)
		}
	}
}

func TestAShipNameOnTwoServersGetsNoNextPrompt(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)

	rec := f.postJSON("/api/ships/twin/next", `{"text":"which one"}`)

	f.wantClash(t, "next", rec, a)
	f.notTyped(t, a, "which one")
}

func TestAShipNameOnTwoServersGetsNoResumeText(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)

	_, typed, err := f.s.TypeResume("twin", "which one")

	if typed || err == nil || !f.namesBothSockets(err.Error(), a) {
		t.Errorf("TypeResume = typed %v, %v; want a refusal naming both sockets", typed, err)
	}
	f.notTyped(t, a, "which one")
}

func TestAShipNameOnTwoServersDoesNotReturnToPort(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)

	f.wantClash(t, "return", f.post("/api/ships/twin/return"), a)
}

func TestAShipNameOnTwoServersIsNotHandedToCommodore(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)

	f.wantClash(t, "commodore", f.postJSON("/api/ships/twin/commodore", `{"kind":"issue"}`), a)
}

func TestALostHandOnANameOnTwoServersIsLeftAlone(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)
	for _, sock := range []string{a, f.stationSock} {
		f.tmuxOn(t, sock, "set-option", "-t", "=twin:", "@admiral-handing", "sent")
	}
	waitUntil(t, "both twins to carry the hand mark", func() bool {
		n := 0
		for _, row := range f.s.view().Sessions() {
			if row.Name == "twin" && row.Options["handing"] == "sent" {
				n++
			}
		}
		return n == 2
	})

	f.s.clearOrphanHand("twin")

	f.s.Outcomes.Close() // records are written on its own goroutine
	recs, err := readOutcomes(f.home, "twin")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(recs, func(r outcomeRec) bool { return r.event == "handing_failed" }) {
		t.Error("a hand was recorded as failed on a name that picks no one ship")
	}
	for _, sock := range []string{a, f.stationSock} {
		if got := strings.TrimSpace(f.tmuxOn(t, sock, "show-options", "-qv", "-t", "=twin:", "@admiral-handing")); got != "sent" {
			t.Errorf("hand mark on %s = %q, want it left", sock, got)
		}
	}
}

func TestAWakeOfANameOnTwoServersIsRefusedNamingBoth(t *testing.T) {
	t.Parallel()
	f, a := twinShips(t)
	f.moor(t, "Twin", "work")

	f.wantClash(t, "wake", f.post("/api/ships/twin/wake"), a)
}
