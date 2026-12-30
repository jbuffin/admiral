package ships

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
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
