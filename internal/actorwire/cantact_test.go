package actorwire_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/actorwire"
	"github.com/jbuffin/admiral/internal/auth"
)

// The server's guard takes the chat service's "a turn that can't act is running" lookup from its Deps.

func TestTheServersGuardRefusesWritesDuringATurnThatCantActForThatFleetOnly(t *testing.T) {
	running := map[string]bool{"work": true}
	sender := "" // the ship whose message started the turn, if one did
	guard := actorwire.Guard(actorwire.Deps{
		FleetKeys:  func() []string { return []string{"work", "home"} },
		ActorToken: func(fleet string) string { return "tok-" + fleet },
		TurnCantAct: func(fleet string) (bool, actor.ShipRef) {
			return running[fleet], actor.ShipRef{Session: sender}
		},
	})
	reached := 0
	h := guard.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached++ }))
	as := func(fleet, method, path string, body ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(strings.Join(body, "")))
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "127.0.0.1:7420"
		req.Header.Set(actor.Header, "tok-"+fleet)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req.WithContext(auth.WithCaller(req.Context(), auth.Known(true))))
		return rec
	}
	if rec := as("work", "POST", "/api/chat/notes"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "ask_question") {
		t.Errorf("work's note during its turn: %d %s; want 403 that points at ask_question", rec.Code, rec.Body)
	}
	// a report, scout or digest turn must not turn a campaign's auto-merge on
	before := reached
	if rec := as("work", "POST", "/api/chat/campaign-commitments", `{"reference":"acme/widgets#20","auto_merge":true}`); rec.Code != http.StatusForbidden || reached != before {
		t.Errorf("work-on with auto_merge during a turn that can't act: %d %s, reached the route %v", rec.Code, rec.Body, reached != before)
	}
	if rec := as("home", "POST", "/api/chat/notes"); rec.Code != http.StatusOK {
		t.Errorf("home's note: %d %s; want 200", rec.Code, rec.Body)
	}
	if rec := as("work", "GET", "/api/ships"); rec.Code != http.StatusOK {
		t.Errorf("work's read during its turn: %d; want 200", rec.Code)
	}
	sender = "w-1"
	if rec := as("work", "POST", "/api/ships/w-1/admiralbot-messages", `{"text":"hi"}`); rec.Code != http.StatusOK {
		t.Errorf("work's reply to the ship whose message started the turn: %d %s; want 200", rec.Code, rec.Body)
	}
	running["work"] = false
	if rec := as("work", "POST", "/api/chat/notes"); rec.Code != http.StatusOK {
		t.Errorf("work's note after its turn: %d; want 200", rec.Code)
	}
}
