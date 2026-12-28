// What a pane's program is started with, and what stops it being started at all.
package conptyhost

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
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

func TestAPaneStartsWithoutTheVariablesItsSpecUnsets(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	session := map[string]string{"PATH": "/bin", "FROM_SESSION": "1", "EMPTY": ""}
	if a := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": session}}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	<-started
	start := func(id int, spec map[string]any) map[string]string {
		spec["command"] = []string{"x"}
		a := w.sent(id, "start_pane", map[string]any{"session": "a", "pane_spec": spec})
		if a.Error != nil {
			t.Fatalf("start_pane: %s", a.Error.Message)
		}
		return (<-started).Env
	}

	env := start(2, map[string]any{"name": "b", "env": map[string]string{"PATH": "/bin", "FROM_REQUEST": "2"},
		"unset": []string{"FROM_SESSION", "FROM_REQUEST", "ADMIRAL_PANE", "NEVER_SET"}})

	for _, name := range []string{"FROM_SESSION", "FROM_REQUEST"} {
		if v, ok := env[name]; ok {
			t.Errorf("the pane was started with %s=%q, which its spec unsets", name, v)
		}
	}
	if v, ok := env["EMPTY"]; !ok || v != "" {
		t.Errorf("an empty variable nothing unset reads %q, %t; want it kept", v, ok)
	}
	if env["ADMIRAL_PANE"] == "" {
		t.Error("a spec unset the pane's own id")
	}
	if got := w.sent(3, "read_session_env", map[string]any{"session": "a", "name": "FROM_SESSION"}).Value; got != "1" {
		t.Errorf("the session's environment reads %q after a pane unset it, want it kept", got)
	}
	if got := start(4, map[string]any{"name": "c", "env": map[string]string{"PATH": "/bin"}})["FROM_SESSION"]; got != "1" {
		t.Errorf("the next pane reads %q, want the session's", got)
	}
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

func TestEveryPaneIsToldTheHostsHomeOverItsRequest(t *testing.T) {
	h, started := spawns(t)
	h.SetHome("/homes/mine")
	w := attach(t, h)
	// Windows compares names without regard to case.
	theirs := map[string]string{"PATH": "/bin", "admiral_home": "elsewhere"}
	panes := []answered{
		w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": theirs}}),
		w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "b", "command": []string{"x"},
			"env": theirs, "unset": []string{"ADMIRAL_HOME"}}}),
	}
	for i, a := range panes {
		if a.Error != nil {
			t.Fatalf("pane %d: %s", i, a.Error.Message)
		}
		env := (<-started).Env
		for name, v := range env {
			if strings.EqualFold(name, "ADMIRAL_HOME") && name != "ADMIRAL_HOME" {
				t.Errorf("pane %d also has %s=%q", i, name, v)
			}
		}
		if env["ADMIRAL_HOME"] != "/homes/mine" {
			t.Errorf("pane %d: ADMIRAL_HOME = %q, want the host's home", i, env["ADMIRAL_HOME"])
		}
	}
}

// A prompt its program raises at once must not be dated before the boat's launch.
func TestAWindowIsStampedBeforeItsProgramStarts(t *testing.T) {
	h, _ := spawns(t)
	w := attach(t, h)
	if a := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": map[string]string{"PATH": "/bin"}}}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	h.now = func() time.Time { return now }
	h.spawn = func(Command) (Process, error) {
		now = now.Add(time.Minute)
		return newStub(), nil
	}
	if a := w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "mate", "command": []string{"x"}, "env": map[string]string{"PATH": "/bin"}}}); a.Error != nil {
		t.Fatalf("start_pane: %s", a.Error.Message)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := h.sessions["a"].panes[1].Window["launched"]; got != "2026-01-02T03:04:05Z" {
		t.Errorf("launched = %q, want the time before the program started", got)
	}
}
