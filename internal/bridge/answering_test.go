// A terminal served by a host that answers the programs' queries itself, against a stub host.
package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

type answeringHost struct {
	sessionhost.SessionHost
	answers bool
	typed   chan []byte
}

func (h answeringHost) ReadSession(context.Context, string) (sessionhost.Session, error) {
	return sessionhost.Session{PaneID: "%1"}, nil
}

func (h answeringHost) Resize(_ context.Context, _ sessionhost.PaneID, cols, rows int) (sessionhost.Size, error) {
	return sessionhost.Size{Cols: cols, Rows: rows}, nil
}

func (h answeringHost) Join(context.Context, sessionhost.PaneID) (sessionhost.View, error) {
	return answeringView{answers: h.answers}, nil
}

func (h answeringHost) SendBytes(_ context.Context, _ sessionhost.PaneID, raw []byte) error {
	h.typed <- raw
	return nil
}

type answeringView struct{ answers bool }

func (v answeringView) Snapshot() sessionhost.PaneSnapshot {
	return sessionhost.PaneSnapshot{Size: sessionhost.Size{Cols: 80, Rows: 20}, AnswersQueries: v.answers}
}
func (answeringView) Output() <-chan []byte          { return nil }
func (answeringView) Sized() <-chan sessionhost.Size { return nil }
func (answeringView) Done() <-chan struct{}          { return nil }
func (answeringView) Leave()                         {}

// joinStub joins a browser to the stub host's chat pane and returns the join it was sent.
func joinStub(t *testing.T, host answeringHost) (join string, send func(string)) {
	t.Helper()
	var asked askedSockets
	s := New("station.sock", oneShip{})
	s.Host, s.Sockets = host, asked.of("_chat-w")
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/chat/w/bridge", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	send = func(msg string) {
		if err := c.Write(t.Context(), websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"type":"join","cols":80,"rows":20}`)
	_, joined, err := c.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return string(joined), send
}

func TestAJoinSaysWhenTheHostAnswersQueries(t *testing.T) {
	join, _ := joinStub(t, answeringHost{answers: true})
	if !strings.Contains(join, `"answers_queries":true`) {
		t.Errorf("the join is %s, want answers_queries", join)
	}
}

func TestAJoinSaysNothingOfAHostThatDoesNotAnswerQueries(t *testing.T) {
	join, _ := joinStub(t, answeringHost{})
	if strings.Contains(join, "answers_queries") {
		t.Errorf("the join is %s, want no answers_queries", join)
	}
}

func TestBinaryInputReachesThePaneByteForByte(t *testing.T) {
	host := answeringHost{answers: true, typed: make(chan []byte, 2)}
	_, send := joinStub(t, host)
	// An old-encoding mouse report at column 168, which is the byte 0xC8.
	send(`{"type":"input","data":"\u001b[M \u00c8#","binary":true}`)
	if got := <-host.typed; string(got) != "\x1b[M \xc8#" {
		t.Errorf("binary input reached the pane as %q, want one byte a character", got)
	}
	send(`{"type":"input","data":"\u00c8"}`)
	if got := <-host.typed; string(got) != "\u00c8" {
		t.Errorf("typed input reached the pane as %q, want it as UTF-8", got)
	}
}
