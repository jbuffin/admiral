package codexlive_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/codexlive"
)

// The fake server runs in the test process, so that is the peer of the client's socket.

const (
	firstRequest  = `{"method":"item/commandExecution/requestApproval","id":0,"params":{"threadId":"` + threadA + `","itemId":"exec-1"}}`
	secondRequest = `{"method":"item/commandExecution/requestApproval","id":"req-2","params":{"threadId":"` + threadA + `","itemId":"exec-2"}}`
)

// peerRig connects to a fake server that asks two things once the thread is resumed.
func peerRig(t *testing.T, set func(codexlive.Config) codexlive.Config) (*fakeServer, *codexlive.Conn, context.Context) {
	t.Helper()
	f := newFake(t, threadA)
	f.push = []string{firstRequest, secondRequest}
	cfg := f.cfg()
	cfg.Timeout = 5 * time.Second
	c, err := connect(t, set(cfg))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return f, c, ctx
}

func nextID(ctx context.Context, t *testing.T, c *codexlive.Conn) json.RawMessage {
	t.Helper()
	frame, err := c.Next(ctx)
	if err != nil {
		t.Fatalf("Next: %v, want the server's request", err)
	}
	var m struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(frame, &m); err != nil || len(m.ID) == 0 {
		t.Fatalf("frame %s carries no id", frame)
	}
	return m.ID
}

// responses returns every message the client has sent that was not a request or a notification.
func (f *fakeServer) responses(ctx context.Context, t *testing.T) []map[string]any {
	t.Helper()
	f.mu.Lock()
	ws := f.conns[0]
	f.mu.Unlock()
	// The pong follows everything the client sent. Its close can't be the signal: Windows may never wake a Unix socket's pending read for one.
	if err := ws.Ping(ctx); err != nil {
		t.Fatalf("the server never read the client's messages: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, raw := range f.raw {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("client sent %q, not JSON", raw)
		}
		if _, ok := m["method"]; !ok {
			out = append(out, m)
		}
	}
	return out
}

func peerIs(pid int, err error) func(net.Conn) (int, error) {
	return func(net.Conn) (int, error) { return pid, err }
}

func TestAPeerInThePaneMayAnswerAndItsReplyReachesTheServer(t *testing.T) {
	for name, pane := range map[string]int{
		"the pane is an ancestor of the server": os.Getppid(),
		"the server is the pane's own process":  os.Getpid(),
	} {
		t.Run(name, func(t *testing.T) {
			f, c, ctx := peerRig(t, func(cfg codexlive.Config) codexlive.Config {
				cfg.PanePID = pane
				return cfg
			})
			if !c.MayAnswer() {
				t.Error("MayAnswer = false, want true for a server in the pane's process tree")
			}
			for i, decision := range []string{"accept", "decline"} {
				if err := c.Reply(ctx, nextID(ctx, t, c), map[string]string{"decision": decision}); err != nil {
					t.Errorf("reply %d: %v", i, err)
				}
			}
			want := []map[string]any{
				{"id": float64(0), "result": map[string]any{"decision": "accept"}},
				{"id": "req-2", "result": map[string]any{"decision": "decline"}},
			}
			if got := f.responses(ctx, t); !reflect.DeepEqual(got, want) {
				t.Errorf("server got %v, want %v", got, want)
			}
		})
	}
}

// readsButCannotReply is what every client that fails the peer check does.
func readsButCannotReply(t *testing.T, set func(codexlive.Config) codexlive.Config) {
	t.Helper()
	f, c, ctx := peerRig(t, set)
	if c.MayAnswer() {
		t.Error("MayAnswer = true, want false")
	}
	if err := c.Reply(ctx, nextID(ctx, t, c), map[string]string{"decision": "accept"}); !errors.Is(err, codexlive.ErrMayNotAnswer) {
		t.Errorf("Reply = %v, want ErrMayNotAnswer", err)
	}
	if id := nextID(ctx, t, c); string(id) != `"req-2"` {
		t.Errorf("next request id = %s, want the stream to go on after a refused reply", id)
	}
	got := f.responses(ctx, t)
	methods, _ := f.seen()
	handshake := []string{"initialize", "initialized", "thread/loaded/list", "thread/resume"}
	if !reflect.DeepEqual(methods, handshake) {
		t.Errorf("client sent %v (responses %v), want only the handshake", methods, got)
	}
}

func TestAPeerOutsideThePaneReadsButCannotReply(t *testing.T) {
	// A process that has exited is nobody's ancestor.
	other := exec.Command(os.Args[0], "-test.run=^$")
	if err := other.Run(); err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]func(codexlive.Config) codexlive.Config{
		"the pane is another process": func(cfg codexlive.Config) codexlive.Config {
			cfg.PanePID = other.Process.Pid
			return cfg
		},
		"the server is the pane's parent": func(cfg codexlive.Config) codexlive.Config {
			cfg.PanePID = os.Getpid()
			return codexlive.WithPeerPID(cfg, peerIs(os.Getppid(), nil))
		},
		"the pane's process is unknown": func(cfg codexlive.Config) codexlive.Config {
			return cfg
		},
		"the peer's pid is unknown": func(cfg codexlive.Config) codexlive.Config {
			cfg.PanePID = os.Getppid()
			return codexlive.WithPeerPID(cfg, peerIs(0, nil))
		},
		"the server's ancestry cannot be read": func(cfg codexlive.Config) codexlive.Config {
			cfg.PanePID = os.Getppid()
			return codexlive.WithPeerPID(cfg, peerIs(999999999, nil))
		},
	} {
		t.Run(name, func(t *testing.T) { readsButCannotReply(t, set) })
	}
}

func TestAnUnreadablePeerReadsButCannotReply(t *testing.T) {
	readsButCannotReply(t, func(cfg codexlive.Config) codexlive.Config {
		cfg.PanePID = os.Getppid()
		// The pid beside the error would pass, so only the error can refuse it.
		return codexlive.WithPeerPID(cfg, peerIs(os.Getpid(), errors.New("no peer credentials")))
	})
}
