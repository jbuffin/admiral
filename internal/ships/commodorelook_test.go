package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
)

func TestTheListKeepsWhatItReadAboutCommodoreForAWhileAndAHandReadsItAgain(t *testing.T) {
	t.Parallel()
	p := newPipeShips(t)
	now := time.Now()
	p.s.commodoreNow = func() time.Time { return now }
	if _, lerr := p.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: p.work, Session: "alpha", Name: "Alpha",
		Skill: launcher.Skill{Kind: "none"}}); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	refusal := func() string {
		t.Helper()
		for _, sh := range p.s.List() {
			if sh.Session == "alpha" {
				return sh.HandRefusal
			}
		}
		t.Fatal("alpha is not listed")
		return ""
	}
	if got := refusal(); got != "" {
		t.Fatalf("hand refusal = %q while the dock has Commodore, want none", got)
	}
	config := p.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"]
	if err := os.RemoveAll(filepath.Join(config, "skills", "commodore")); err != nil {
		t.Fatal(err)
	}

	now = now.Add(commodoreFresh - time.Millisecond)
	if got := refusal(); got != "" {
		t.Errorf("hand refusal = %q before the last reading is stale, want the list to keep that reading", got)
	}
	mux := http.NewServeMux()
	p.s.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/alpha/commodore", strings.NewReader(`{"kind":"issue"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Commodore is not installed") {
		t.Errorf("hand = %d %s, want it refused for the missing Commodore", rec.Code, rec.Body)
	}

	now = now.Add(time.Millisecond)
	if got := refusal(); got != "" {
		t.Errorf("hand refusal = %q as the reading turns stale, want the list not to wait for a new one", got)
	}
	p.s.commodoreLooks.reading.Wait()
	if got := refusal(); !strings.Contains(got, "Commodore is not installed") {
		t.Errorf("hand refusal = %q after the new reading, want the missing Commodore", got)
	}

	skill := filepath.Join(config, "skills", "commodore")
	if err := errors.Join(os.MkdirAll(skill, 0o755), os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: commodore\n---\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(commodoreExpired)
	if got := refusal(); got != "" {
		t.Errorf("hand refusal = %q from an expired reading, want the disk read first", got)
	}
}

func TestTheShipsArePushedWhenCommodoreIsRemovedOrInstalledAndNothingElseChanges(t *testing.T) {
	t.Parallel()
	p := newPipeShips(t)
	start := time.Now()
	var aged atomic.Int64
	p.s.commodoreNow = func() time.Time { return start.Add(time.Duration(aged.Load())) }
	if _, lerr := p.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: p.work, Session: "alpha", Name: "Alpha",
		Skill: launcher.Skill{Kind: "none"}}); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	if err := p.host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.run(t)
	srv := httptest.NewServer((&server.Server{Hub: p.s.Hub, Modules: []server.Module{p.s}}).Handler())
	t.Cleanup(srv.Close)
	read, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(read, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	pushed := func(want string) {
		t.Helper()
		last := "no ship"
		for {
			_, data, err := conn.Read(read)
			if err != nil {
				t.Fatalf("never pushed alpha with hand refusal %q; last %q: %v", want, last, err)
			}
			var m struct {
				Type  string `json:"type"`
				Ships []Ship `json:"ships"`
			}
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			for _, sh := range m.Ships {
				if m.Type != "ships" || sh.Session != "alpha" {
					continue
				}
				if last = sh.HandRefusal; (want == "") == (last == "") && strings.Contains(last, want) {
					return
				}
			}
		}
	}
	// reread turns the reading stale, waits for the next one, and lets a tick see it.
	reread := func() {
		aged.Add(int64(commodoreFresh))
		p.pass()
		p.s.commodoreLooks.reading.Wait()
		p.pass()
	}
	pushed("")
	p.pass()

	skill := filepath.Join(p.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"], "skills", "commodore")
	if err := os.RemoveAll(skill); err != nil {
		t.Fatal(err)
	}
	reread()
	pushed("Commodore is not installed")

	if err := errors.Join(os.MkdirAll(skill, 0o755), os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: commodore\n---\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	reread()
	pushed("")
}
