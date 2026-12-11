package bridge

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type oneShip struct{}

func (oneShip) Get(session string) (ships.Ship, bool) {
	return ships.Ship{Session: session, Status: ships.StatusUnderway}, session == "ship"
}
func (oneShip) InputSeen(string) (ships.Ship, error)   { return ships.Ship{}, nil }
func (oneShip) Crew(string) ([]sessionhost.Crew, bool) { return nil, false }
func (oneShip) CrewInputSeen(string, string) (sessionhost.Crew, error) {
	return sessionhost.Crew{}, ships.ErrNotFound
}

// A ship with no pane to join closes its browser's socket, and the server goes on answering.
func TestFailedAttachClosesTheSocketAndTheServerStillAnswers(t *testing.T) {
	r := newRig(t)
	s := New(r.sock, oneShip{})
	s.Host = r.host()
	mux := http.NewServeMux()
	s.Routes(mux)
	mux.HandleFunc("GET /ping", func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusNoContent) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := r.dial(srv.URL).c
	if err := c.Write(r.ctx, websocket.MessageText, []byte(`{"type":"join","cols":80,"rows":24}`)); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(r.ctx)
	if status := websocket.CloseStatus(err); status != websocket.StatusInternalError {
		t.Fatalf("read = %q, close status %d (%v), want the socket closed as one that could not attach", data, status, err)
	}

	res, err := http.Get(srv.URL + "/ping")
	if err != nil {
		t.Fatalf("the server stopped answering after a failed attach: %v", err)
	}
	res.Body.Close()
}
