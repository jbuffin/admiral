// What a pane's program is started with, and what stops it being started at all.
package conptyhost

import (
	"encoding/json"
	"strings"
	"testing"
)

// spawns is a host that records the command of every program it starts.
func spawns(t *testing.T) (*Host, chan Command) {
	t.Helper()
	h := New("v")
	started := make(chan Command, 16)
	h.spawn = func(c Command) (Process, error) {
		started <- c
		return newStub(), nil
	}
	t.Cleanup(h.Close)
	return h, started
}

// sent makes one request and gives its answer.
func (w *wire) sent(id int, op string, fields map[string]any) answered {
	w.t.Helper()
	fields["id"], fields["op"] = id, op
	body, err := json.Marshal(fields)
	if err != nil {
		w.t.Fatal(err)
	}
	w.send(string(body))
	_, a := w.until(id)
	return a
}

func TestEveryPaneIsToldItsOwnId(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	theirs := map[string]string{"PATH": "/bin", "ADMIRAL_PANE": "%999"}
	ship := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": theirs}})
	boat := w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "b", "command": []string{"x"}, "env": theirs}})
	for i, a := range []answered{ship, boat} {
		if a.Error != nil {
			t.Fatalf("start %d: %s", i, a.Error.Message)
		}
		own, _, _ := strings.Cut(a.Pane, "@")
		if got := (<-started).Env["ADMIRAL_PANE"]; got != own {
			t.Errorf("pane %s was started with ADMIRAL_PANE %q, want %q", a.Pane, got, own)
		}
	}
	if got := w.sent(3, "read_session_env", map[string]any{"session": "a", "name": "ADMIRAL_PANE"}).Value; got != "%999" {
		t.Errorf("the session's own environment reads %q, want what the request gave", got)
	}
}

func TestOptionsNobodyCouldSetLaterStartNothing(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	bad := [][2]string{{"No Good", "x"}}
	long := [][2]string{{"title", strings.Repeat("x", 20_000)}}
	if a := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "ok", "argv": []string{"x"}}}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	<-started
	id := 1
	for name, opts := range map[string][][2]string{"a bad name": bad, "a value over the bound": long} {
		for what, req := range map[string]map[string]any{
			"session options": {"spec": map[string]any{"name": "new", "argv": []string{"x"}, "options": opts}},
			"pane options":    {"spec": map[string]any{"name": "new", "argv": []string{"x"}, "pane_options": opts}},
			"a boat's":        {"session": "ok", "pane_spec": map[string]any{"name": "b", "command": []string{"x"}, "env": map[string]string{"PATH": "/bin"}, "pane_options": opts}},
		} {
			id++
			op := "start_session"
			if req["pane_spec"] != nil {
				op = "start_pane"
			}
			if a := w.sent(id, op, req); a.Error == nil {
				t.Errorf("%s with %s was accepted", what, name)
			}
			if len(started) > 0 {
				<-started
				t.Errorf("%s with %s started a program", what, name)
			}
		}
	}
	if a := w.sent(100, "has_session", map[string]any{"session": "new"}); a.Found {
		t.Error("a refused start left a session behind")
	}
}
