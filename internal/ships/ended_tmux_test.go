// Closing a crew boat and dismissing a ship tell Service.Ended before they report done.
package ships

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// endedRecorder notes what Service.Ended had been told by the time the response was first written.
type endedRecorder struct {
	*httptest.ResponseRecorder
	mu            sync.Mutex
	told, atReply []string
	replied       sync.Once
}

func recordEnded(s *Service) *endedRecorder {
	r := &endedRecorder{ResponseRecorder: httptest.NewRecorder()}
	s.Ended = func(session, crew string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.told = append(r.told, session+"/"+crew)
	}
	return r
}

func (r *endedRecorder) reply() {
	r.replied.Do(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.atReply = slices.Clone(r.told)
	})
}

func (r *endedRecorder) WriteHeader(code int) {
	r.reply()
	r.ResponseRecorder.WriteHeader(code)
}

func (r *endedRecorder) Write(b []byte) (int, error) {
	r.reply()
	return r.ResponseRecorder.Write(b)
}

// toldBeforeReply posts to path and checks that want was told before the answer went out.
func (r *endedRecorder) toldBeforeReply(t *testing.T, mux http.Handler, path, want string) {
	t.Helper()
	mux.ServeHTTP(r, httptest.NewRequest("POST", path, nil))
	if r.Code != http.StatusOK {
		t.Fatalf("POST %s = %d %s, want 200", path, r.Code, r.Body)
	}
	if !slices.Contains(r.atReply, want) {
		t.Errorf("Ended had been told of %q when the answer went out, want %q among them", r.atReply, want)
	}
}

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

	recordEnded(f.s).toldBeforeReply(t, f.mux, "/api/ships/alpha/crew/scout/close", "alpha/scout")
}

func TestEndedIsToldOfADismissedMooredShipBeforeTheDismissReportsDone(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work")

	recordEnded(f.s).toldBeforeReply(t, f.mux, "/api/ships/"+session+"/dismiss", session+"/")
}

func TestEndedIsToldOfADismissedShipBeforeTheDismissReportsDone(t *testing.T) {
	t.Parallel()
	r := newDraftRig(t)
	if sess := r.exitedPane(t, "1"); status(sess, time.Now()) != StatusAnchored {
		t.Fatalf("status = %s, want anchored", status(sess, time.Now()))
	}

	recordEnded(r.s).toldBeforeReply(t, r.mux, "/api/ships/saltpaw/dismiss", "saltpaw/")
}
