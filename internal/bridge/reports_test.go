// What a browser's input does to a stop: a terminal report is passed on, and only an answer clears it.
package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type sendingHost struct {
	answeringHost
	sent chan string
}

func (h sendingHost) SendBytes(_ context.Context, _ sessionhost.PaneID, p []byte) error {
	h.sent <- string(p)
	return nil
}

// stopShips is one ship with one crew boat, counting the stops their input clears.
type stopShips struct {
	mu            sync.Mutex
	status, boat  string
	missing       bool
	seen, seenBot int
}

func (s *stopShips) Get(session string) (ships.Ship, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ships.Ship{Session: session, Status: s.status}, !s.missing
}

func (s *stopShips) InputSeen(string) (ships.Ship, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen++
	sh := ships.Ship{Status: s.status}
	switch {
	case s.missing:
		return ships.Ship{}, ships.ErrNotFound
	case s.status == ships.StatusAnchored:
		return sh, ships.ErrExited
	}
	return sh, nil
}

func (s *stopShips) Crew(string) ([]sessionhost.Crew, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []sessionhost.Crew{{Name: "mate", WindowID: "@2", PaneID: "%2", State: s.boat}}, !s.missing
}

func (s *stopShips) CrewInputSeen(string, string) (sessionhost.Crew, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seenBot++
	c := sessionhost.Crew{State: s.boat}
	if s.boat == sessionhost.CrewAnchored {
		return c, ships.ErrExited
	}
	return c, nil
}

func (s *stopShips) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *stopShips) cleared() (ship, boat int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen, s.seenBot
}

type stopRig struct {
	t     *testing.T
	ships *stopShips
	sent  chan string
	c     *websocket.Conn
}

// joinShip joins a browser to the waiting ship, or to its waiting crew boat.
func joinShip(t *testing.T, path string) *stopRig {
	t.Helper()
	r := &stopRig{t: t, sent: make(chan string, 8),
		ships: &stopShips{status: ships.StatusNeedsYou, boat: sessionhost.CrewNeedsYou}}
	s := New("station.sock", r.ships)
	s.Host = sendingHost{sent: r.sent}
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	r.c = c
	r.write(map[string]any{"type": "join", "cols": 80, "rows": 20})
	if _, err := r.read(); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *stopRig) write(m map[string]any) {
	r.t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.c.Write(r.t.Context(), websocket.MessageText, data); err != nil {
		r.t.Fatal(err)
	}
}

func (r *stopRig) input(data string) { r.write(map[string]any{"type": "input", "data": data}) }

// read is the next message that is not the pane's size, which follows every join.
func (r *stopRig) read() (string, error) {
	for {
		_, data, err := r.c.Read(r.t.Context())
		if err != nil || !strings.Contains(string(data), `"type":"size"`) {
			return string(data), err
		}
	}
}

// refusal is the reply to an input the pane must not get, or a failure as soon as it does.
func (r *stopRig) refusal() (string, error) {
	r.t.Helper()
	var data string
	var err error
	replied := make(chan struct{})
	go func() {
		data, err = r.read()
		close(replied)
	}()
	select {
	case got := <-r.sent:
		r.t.Fatalf("the pane got %q", got)
	case <-replied:
		if len(r.sent) != 0 {
			r.t.Fatalf("the pane got %q", <-r.sent)
		}
	}
	return data, err
}

// delivered is what reached the pane; a stop it cleared was cleared before.
func (r *stopRig) delivered(data string) {
	r.t.Helper()
	r.input(data)
	select {
	case got := <-r.sent:
		if got != data {
			r.t.Errorf("the pane got %q, want %q", got, data)
		}
	case <-r.t.Context().Done():
		r.t.Fatalf("%q never reached the pane", data)
	}
}

var terminalReports = map[string]string{
	"pointer motion":           "\x1b[<35;10;5M",
	"wheel":                    "\x1b[<64;10;5M",
	"press":                    "\x1b[<0;10;5M",
	"release":                  "\x1b[<0;10;5m",
	"old form":                 "\x1b[MC*%",
	"old form past column 95":  "\x1b[M \u00a0\u00ff",
	"focus in":                 "\x1b[I",
	"focus out":                "\x1b[O",
	"several reports":          "\x1b[<35;10;5M\x1b[<35;11;5M\x1b[MC*%\x1b[O",
	"cursor position":          "\x1b[5;1R",
	"cursor past F3":           "\x1b[1;17R",
	"cursor in the first cell": "\x1b[1;1R",
	"private cursor position":  "\x1b[?1;2R",
	"device attributes":        "\x1b[?1;2c",
	"secondary attributes":     "\x1b[>0;276;0c",
	"device status":            "\x1b[0n",
	"mode report":              "\x1b[?2004;1$y",
	"window size":              "\x1b[8;20;80t",
	"color":                    "\x1b]11;rgb:0000/0000/0000\x1b\\",
	"palette color":            "\x1b]4;1;rgb:cdcd/0000/0000\x1b\\",
	"status strings": "\x1bP1$r0m\x1b\\\x1bP1$r0\"q\x1b\\\x1bP1$r61;1\"p\x1b\\" +
		"\x1bP1$r1;24r\x1b\\\x1bP1$r2 q\x1b\\\x1bP0$r\x1b\\",
}

func TestInputThatIsOnlyTerminalReportsReachesThePaneAndClearsNoStop(t *testing.T) {
	for _, path := range []string{"/ws/bridge/ship", "/ws/bridge/ship/crew/mate"} {
		for name, data := range terminalReports {
			t.Run(path+" "+name, func(t *testing.T) {
				r := joinShip(t, path)
				r.delivered(data)
				if ship, boat := r.ships.cleared(); ship != 0 || boat != 0 {
					t.Errorf("%q cleared %d ship and %d crew boat stops, want none", data, ship, boat)
				}
			})
		}
	}
}

func TestInputThatHoldsAKeyClearsTheStop(t *testing.T) {
	for name, data := range map[string]string{
		"a letter":                    "y",
		"escape":                      "\x1b",
		"an arrow":                    "\x1b[A",
		"a report then a key":         "\x1b[<35;10;5My",
		"a key then a report":         "y\x1b[<35;10;5M",
		"a partial report":            "\x1b[<35;10",
		"an old report cut by return": "\x1b[MC*\r",
		"text shaped as a status":     "\x1bP1$ry\x1b\\",
		"shift F3":                    "\x1b[1;2R",
		"every modifier with F3":      "\x1b[1;16R",
	} {
		t.Run(name, func(t *testing.T) {
			r := joinShip(t, "/ws/bridge/ship")
			r.delivered(data)
			if ship, _ := r.ships.cleared(); ship != 1 {
				t.Errorf("%q cleared %d stops, want 1", data, ship)
			}
		})
	}
	t.Run("on a crew boat", func(t *testing.T) {
		r := joinShip(t, "/ws/bridge/ship/crew/mate")
		r.delivered("y")
		if ship, boat := r.ships.cleared(); ship != 0 || boat != 1 {
			t.Errorf("cleared %d ship and %d crew boat stops, want only the boat's", ship, boat)
		}
	})
}

func TestAReportToAnExitedShipIsRefused(t *testing.T) {
	for path, exit := range map[string]func(*stopShips){
		"/ws/bridge/ship":           func(s *stopShips) { s.status = ships.StatusAnchored },
		"/ws/bridge/ship/crew/mate": func(s *stopShips) { s.boat = sessionhost.CrewAnchored },
	} {
		t.Run(path, func(t *testing.T) {
			r := joinShip(t, path)
			r.delivered("\x1b[I") // the join has finished once an input is through
			r.ships.set(func() { exit(r.ships) })
			r.input("\x1b[<35;10;5M")
			got, err := r.refusal()
			if want := `{"reason":"anchored","type":"refused"}`; got != want {
				t.Errorf("the reply is %s (%v), want %s", got, err, want)
			}
		})
	}
}

func TestAReportToAShipThatIsGoneClosesTheBridge(t *testing.T) {
	r := joinShip(t, "/ws/bridge/ship")
	r.delivered("\x1b[I") // the join has finished once an input is through
	r.ships.set(func() { r.ships.missing = true })
	r.input("\x1b[<35;10;5M")
	data, err := r.refusal()
	if status := websocket.CloseStatus(err); status != websocket.StatusGoingAway {
		t.Fatalf("read = %q, close status %d (%v), want the bridge closed as ended", data, status, err)
	}
}
