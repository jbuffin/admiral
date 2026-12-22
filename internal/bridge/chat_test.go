// A fleet's AdmiralBot terminal on its own route, which opens that fleet's chat session and no other.
package bridge

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// chatHost is a host that is only there: the stand-in check asks Sockets, never the host.
type chatHost struct{ sessionhost.SessionHost }

type askedSockets struct {
	mu    sync.Mutex
	asked []string
}

func (a *askedSockets) of(live ...string) func(string) []string {
	return func(session string) []string {
		a.mu.Lock()
		a.asked = append(a.asked, session)
		a.mu.Unlock()
		if slices.Contains(live, session) {
			return []string{"fleet.sock"}
		}
		return nil
	}
}

func (a *askedSockets) reset() {
	a.mu.Lock()
	a.asked = nil
	a.mu.Unlock()
}

func (a *askedSockets) sessions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asked)
}

func dialChat(t *testing.T, srv *httptest.Server, path string) (*websocket.Conn, int, error) {
	t.Helper()
	c, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+path, nil)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if err == nil {
		t.Cleanup(func() { _ = c.CloseNow() })
	}
	return c, status, err
}

func TestAFleetsChatRouteOpensItsChatSessionAndNoShip(t *testing.T) {
	var asked askedSockets
	s := New("station.sock", oneShip{})
	s.Host, s.Sockets = chatHost{}, asked.of("_chat-w")
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if _, status, err := dialChat(t, srv, "/ws/chat/w/bridge"); err != nil {
		t.Fatalf("%v (status %d), want the fleet's chat stand-in upgraded", err, status)
	}
	if got := asked.sessions(); !slices.Equal(got, []string{"_chat-w"}) {
		t.Errorf("the route looked up sessions %q, want only _chat-w, built here", got)
	}
}

func TestAFleetsChatRouteAnswers404ForAKeyThatNamesNoChat(t *testing.T) {
	var asked askedSockets
	s := New("station.sock", oneShip{})
	s.Host, s.Sockets = chatHost{}, asked.of("_chat-w", "_chat-w x", "ship", "_setup", "_chat")
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if _, _, err := dialChat(t, srv, "/ws/chat/w/bridge"); err != nil {
		t.Fatalf("the fleet that has a chat: %v", err)
	}
	asked.reset()
	for _, key := range []string{"other", "ship", "setup", "w.x", "w%20x", "w%2Fx", "%2E", "%2E%2E", "-", "w-"} {
		if _, status, err := dialChat(t, srv, "/ws/chat/"+key+"/bridge"); err == nil || status != http.StatusNotFound {
			t.Errorf("/ws/chat/%s/bridge: status %d (%v), want 404", key, status, err)
		}
	}
	for _, session := range asked.sessions() {
		if !strings.HasPrefix(session, "_chat-") || session == "_chat-w" {
			t.Errorf("a key looked up the session %q, want only _chat-<key> for keys that are fleet keys", session)
		}
	}
	if _, status, err := dialChat(t, srv, "/ws/chat/w/bridge/crew/x"); err == nil || status != http.StatusNotFound {
		t.Errorf("a crew path on the chat route: status %d (%v), want 404", status, err)
	}
}

// A browser on the chat route joins the fleet's chat pane, sees its output and types into it.
func TestAFleetsChatRouteJoinsItsChatPaneAndTypesIntoIt(t *testing.T) {
	r := newRig(t)
	r.run(nil, "new-session", "-d", "-s", "_chat-w", "-x", "80", "-y", "20", "echo chat-ready; exec cat")
	r.run(nil, "new-session", "-d", "-s", "ship", "-x", "80", "-y", "20", "exec cat")
	s := New(r.sock, oneShip{})
	s.Host = r.host()
	url := r.serve(s)

	open := func(path string) terminal {
		c, _, err := websocket.Dial(r.ctx, "ws"+strings.TrimPrefix(url, "http")+path, nil)
		if err != nil {
			r.t.Fatalf("%s: %v", path, err)
		}
		r.t.Cleanup(func() { _ = c.CloseNow() })
		c.SetReadLimit(1 << 20)
		return terminal{r, c}
	}
	w := open("/ws/chat/w/bridge")
	w.send(`{"type":"join","cols":80,"rows":20}`)
	if j := w.join(); !strings.Contains(j.Screen, "chat-ready") {
		t.Errorf("the join's screen is %q, want the chat pane's", j.Screen)
	}
	w.send(`{"type":"input","data":"ahoy bot\r"}`)
	var out strings.Builder
	for !strings.Contains(out.String(), "ahoy bot") {
		typ, data, err := w.c.Read(r.ctx)
		if err != nil {
			t.Fatalf("no echo of the typed text, got %q: %v", out.String(), err)
		}
		if typ == websocket.MessageBinary {
			out.Write(data)
		}
	}

	// The route names a chat session only: a ship's session name is no fleet's.
	if _, resp, err := websocket.Dial(r.ctx, "ws"+strings.TrimPrefix(url, "http")+"/ws/chat/ship/bridge", nil); err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("/ws/chat/ship/bridge opened the ship's session, want 404: %v", err)
	}
}
