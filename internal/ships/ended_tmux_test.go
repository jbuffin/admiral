// Closing a crew boat and dismissing a ship tell Service.Ended before they report done.
package ships

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestEndedIsToldOfAClosedCrewBoatBeforeTheCloseReportsDone(t *testing.T) {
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
	rec := httptest.NewRecorder()
	var told []string
	f.s.Ended = func(session, crew string) {
		if rec.Body.Len() != 0 {
			t.Error("told after the close had reported done")
		}
		told = append(told, session+"/"+crew)
	}

	f.mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/alpha/crew/scout/close", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("close = %d %s, want 200", rec.Code, rec.Body)
	}
	if !slices.Equal(told, []string{"alpha/scout"}) {
		t.Errorf("Ended told of %q, want alpha/scout once", told)
	}
}

func TestEndedIsToldOfADismissedMooredShipBeforeTheDismissReportsDone(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work")
	rec := httptest.NewRecorder()
	var told []string
	f.s.Ended = func(session, crew string) {
		if rec.Body.Len() != 0 {
			t.Error("told after the dismiss had reported done")
		}
		told = append(told, session+"/"+crew)
	}

	f.mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/"+session+"/dismiss", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
	if !slices.Equal(told, []string{session + "/"}) {
		t.Errorf("Ended told of %q, want the whole ship %s once", told, session)
	}
}

func TestEndedIsToldOfADismissedShipBeforeTheDismissReportsDone(t *testing.T) {
	t.Parallel()
	r := newDraftRig(t)
	if sess := r.exitedPane(t, "1"); status(sess, time.Now()) != StatusAnchored {
		t.Fatalf("status = %s, want anchored", status(sess, time.Now()))
	}
	rec := httptest.NewRecorder()
	var told []string
	r.s.Ended = func(session, crew string) {
		if rec.Body.Len() != 0 {
			t.Error("told after the dismiss had reported done")
		}
		told = append(told, session+"/"+crew)
	}

	r.mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/saltpaw/dismiss", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
	if !slices.Equal(told, []string{"saltpaw/"}) {
		t.Errorf("Ended told of %q, want the whole ship saltpaw once", told)
	}
}
