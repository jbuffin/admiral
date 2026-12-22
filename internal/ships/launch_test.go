package ships

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/testexe"
)

func launchPost(t *testing.T, s *Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.serveLaunch(rec, httptest.NewRequest("POST", "/api/ships", strings.NewReader(body)))
	return rec
}

// guardedHome is a home where claude's guard probe and its judge probes passed in fleet
// work, the way the probe runner leaves it.
func guardedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	store, now := capabilities.Open(home), time.Now()
	if err := store.RecordVersion("work", "claude", "2.1.300", now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []capabilities.ID{capabilities.AutopilotGuard, capabilities.JudgeNoTools, capabilities.JudgeNoNetwork} {
		if err := store.Record("work", "claude", "2.1.300", id, capabilities.Result{Passed: true, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// fakeClaude is a claude executable that is never run, resolved the way a loaded config resolves one, so the
// judge harness is found without the test's PATH.
func fakeClaude(t *testing.T) string {
	t.Helper()
	return testexe.Program()
}

// claudeEnv points a claude harness at a config directory of its own, holding a Commodore skill, so a launch
// never reads the developer's ~/.claude and a runner with none still finds Commodore.
func claudeEnv(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	skill := filepath.Join(dir, "skills", "commodore")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: commodore\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"CLAUDE_CONFIG_DIR": dir}
}

// fleets are the configured fleets the launch tests name: work docks claude and codex, home claude.
func fleets(t *testing.T) []config.Fleet {
	dock := func(n string) config.Harness {
		h := config.Harness{Name: n, Executable: n, Found: true}
		if n == "claude" {
			h.Executable, h.Env = fakeClaude(t), claudeEnv(t)
		}
		return h
	}
	return []config.Fleet{
		{Key: "work", Name: "Work", Harnesses: []config.Harness{dock("claude"), dock("codex")}},
		{Key: "home", Name: "Home", Harnesses: []config.Harness{dock("claude")}},
	}
}

func TestLaunchAPIRefusesWhatAutopilotModeMayNotClaim(t *testing.T) {
	t.Parallel()
	fl := fleets(t)
	held := 0
	s := &Service{
		RiskAccepted: acceptAll,
		Host:         newTestHost("tmux", t.TempDir()+"/tmux.sock"), // never run: not ready
		Launcher: &launcher.Launcher{Home: guardedHome(t), Config: func() *config.Config {
			return &config.Config{Fleets: fl, Resources: map[string]config.Resource{"phone": {Capacity: 1}}}
		}},
		Reserve: func(names []string) (func(), string, string) {
			if held > 0 {
				return nil, names[0], "busy"
			}
			held++
			return func() { held-- }, "", ""
		},
	}
	dir := t.TempDir()
	base := `"fleet":"work","harness":"claude","dir":` + strconv.Quote(dir) + `,"skill":{"kind":"none"}`

	if rec := launchPost(t, s, `{`+base+`,"autopilot":true,"resources":["nope"]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown resource = %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := launchPost(t, s, `{`+strings.Replace(base, `"claude"`, `"codex"`, 1)+`,"autopilot":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("autopilot on a harness the guard does not cover = %d %s, want 400", rec.Code, rec.Body)
	}

	held++ // another ship holds the one unit
	if rec := launchPost(t, s, `{`+base+`,"resources":["phone"]}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "phone") {
		t.Errorf("a busy resource = %d %s, want 409 naming phone", rec.Code, rec.Body)
	}
	held--

	// The launch fails after it took the unit (the service has no tmux): the unit is given back.
	if rec := launchPost(t, s, `{`+base+`,"resources":["phone"]}`); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "tmux not found") {
		t.Errorf("a launch with no tmux = %d %s, want 503 naming tmux", rec.Code, rec.Body)
	}
	if held != 0 {
		t.Errorf("a failed launch left %d unit(s) held, want none", held)
	}
}

// The cap counts every ship underway or needing you, however it was launched; it
// refuses an autopilot launch and never an interactive one.
func TestAutopilotLaunchOverTheCapIsRefusedButAHandLaunchIsNot(t *testing.T) {
	t.Parallel()
	fl := fleets(t)
	s := &Service{
		RiskAccepted: acceptAll,
		Host:         newTestHost("tmux", t.TempDir()+"/tmux.sock"), // never run: not ready
		Launcher:     &launcher.Launcher{Home: guardedHome(t), Config: func() *config.Config { return &config.Config{Fleets: fl, MaxShips: 1} }},
	}
	s.holdUnlisted(OrderKey{"s", "o1"}, "ship-1", "p", nil)
	base := `"fleet":"work","harness":"claude","dir":` + strconv.Quote(t.TempDir()) + `,"skill":{"kind":"none"}`

	if rec := launchPost(t, s, `{`+base+`,"autopilot":true}`); rec.Code != http.StatusConflict {
		t.Errorf("an autopilot launch over the cap = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := launchPost(t, s, `{`+base+`}`); rec.Code == http.StatusConflict {
		t.Errorf("an interactive launch over the cap = %d %s, want it never refused by the cap", rec.Code, rec.Body)
	}
}

// Without a passed guard probe in the launch's fleet, autopilot mode is refused with the
// same 400 the old harness list gave, nothing starts, and the Inbox says so once.
func TestAutopilotLaunchWithoutAProvenGuardIsRefusedAndNoticed(t *testing.T) {
	t.Parallel()
	fl := fleets(t)
	fl = append(fl, config.Fleet{Key: "lab", Name: "Lab", Harnesses: fl[1].Harnesses})
	home := guardedHome(t) // proven in work only
	s := &Service{
		RiskAccepted: acceptAll,
		Host:         newTestHost("tmux", t.TempDir()+"/tmux.sock"), // never run: a launch that got through would be a 503
		Launcher:     &launcher.Launcher{Home: home, Config: func() *config.Config { return &config.Config{Fleets: fl} }},
	}
	dir := t.TempDir()
	body := func(fleet, harness string) string {
		return `{"fleet":"` + fleet + `","harness":"` + harness + `","dir":` + strconv.Quote(dir) + `,"skill":{"kind":"none"},"autopilot":true}`
	}
	notices := func() []string {
		names, _ := filepath.Glob(filepath.Join(home, "inbox", "_admiral", "notice-*.json"))
		var titles []string
		for _, n := range names {
			raw, _ := os.ReadFile(n)
			titles = append(titles, string(raw))
		}
		return titles
	}

	for _, tc := range []struct{ fleet, harness, why string }{
		{"home", "claude", "proven in work, not in home"},
		{"lab", "claude", "proven in work, not in lab"},
	} {
		rec := launchPost(t, s, body(tc.fleet, tc.harness))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("autopilot on %s in %s (%s) = %d %s, want 400", tc.harness, tc.fleet, tc.why, rec.Code, rec.Body)
		}
		if msg := strings.ToLower(rec.Body.String()); !strings.Contains(msg, tc.harness) || !strings.Contains(msg, "guard") {
			t.Errorf("the 400 body %s must name the harness and the missing guard", rec.Body)
		}
	}
	if got := len(notices()); got != 2 {
		t.Fatalf("two refusals in two fleets left %d notices, want 2", got)
	}
	launchPost(t, s, body("lab", "claude"))
	if got := len(notices()); got != 2 {
		t.Errorf("a repeated refusal stacked a notice: %d notices, want 2", got)
	}

	// The same launch where the guard is proven starts as before: it gets as far as the host.
	if rec := launchPost(t, s, body("work", "claude")); rec.Code == http.StatusBadRequest {
		t.Errorf("autopilot on claude in work, where the guard passed = %d %s, want it admitted", rec.Code, rec.Body)
	}
	// A hand launch never asks for the guard.
	if rec := launchPost(t, s, strings.Replace(body("home", "claude"), `,"autopilot":true`, "", 1)); rec.Code == http.StatusBadRequest {
		t.Errorf("a hand launch in home = %d %s, want it unaffected by the guard", rec.Code, rec.Body)
	}
}

// A fleet or dock the config doesn't have is a 404 before the gate, as in Launch, and posts no notice.
func TestAutopilotLaunchOnAnUnknownFleetOrDockIs404AndPostsNoNotice(t *testing.T) {
	t.Parallel()
	fl := fleets(t)
	home := guardedHome(t)
	s := &Service{
		Host:     newTestHost("tmux", t.TempDir()+"/tmux.sock"),
		Launcher: &launcher.Launcher{Home: home, Config: func() *config.Config { return &config.Config{Fleets: fl} }},
	}
	dir := t.TempDir()
	for _, tc := range []struct{ fleet, harness string }{{"wrok", "claude"}, {"home", "codex"}} {
		body := `{"fleet":"` + tc.fleet + `","harness":"` + tc.harness + `","dir":` + strconv.Quote(dir) + `,"skill":{"kind":"none"},"autopilot":true}`
		if rec := launchPost(t, s, body); rec.Code != http.StatusNotFound {
			t.Errorf("autopilot on %s in %s = %d %s, want 404", tc.harness, tc.fleet, rec.Code, rec.Body)
		}
	}
	if names, _ := filepath.Glob(filepath.Join(home, "inbox", "_admiral", "notice-*.json")); len(names) != 0 {
		t.Errorf("an unknown fleet or dock posted %d notices, want none", len(names))
	}
}

// Only AdmiralBot's own token context, never a body field, lifts the cap; its launch still counts.
func TestAnAdmiralBotInstructionLaunchIsNeverBlockedByTheCapButStillCounts(t *testing.T) {
	t.Parallel()
	fl := fleets(t)
	s := &Service{
		RiskAccepted: acceptAll,
		Host:         newTestHost("tmux", t.TempDir()+"/tmux.sock"), // never run: a launch that got past the cap is a 503
		Launcher:     &launcher.Launcher{Home: guardedHome(t), Config: func() *config.Config { return &config.Config{Fleets: fl, MaxShips: 2} }},
	}
	s.holdUnlisted(OrderKey{"s", "o1"}, "ship-1", "p", nil)
	body := `{"fleet":"work","harness":"claude","dir":` + strconv.Quote(t.TempDir()) + `,"skill":{"kind":"none"},"autopilot":true}`
	viaBody := strings.Replace(body, `"autopilot":true`, `"autopilot":true,"via":"admiralbot","by":"proposal"`, 1)

	post := func(b string, bot bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/ships", strings.NewReader(b))
		if bot {
			req = req.WithContext(actor.WithFleet(context.Background(), "work"))
		}
		s.serveLaunch(rec, req)
		return rec
	}

	if rec := post(body, false); rec.Code == http.StatusConflict {
		t.Fatalf("a hand autopilot launch under the cap = %d %s, want it admitted", rec.Code, rec.Body)
	}
	// A ship the instruction launch left behind fills the cap.
	s.holdUnlisted(OrderKey{"s", "o2"}, "ship-2", "p", nil)

	if rec := post(body, true); rec.Code == http.StatusConflict {
		t.Errorf("an AdmiralBot launch over the cap = %d %s, want it never refused by the cap", rec.Code, rec.Body)
	}
	if rec := post(body, false); rec.Code != http.StatusConflict {
		t.Errorf("the same launch by hand over the cap = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := post(viaBody, false); rec.Code != http.StatusConflict {
		t.Errorf("a body claiming via admiralbot, with no AdmiralBot token, over the cap = %d %s, want 409", rec.Code, rec.Body)
	}

}
