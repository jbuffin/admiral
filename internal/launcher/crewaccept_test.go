// A crew boat refused for a missing acceptance says which one and tells the lead to stop.
package launcher_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

// TestMain pins the platform: the Linux lists are shorter than the Mac's, so the real gates would name fewer missing acceptances there.
func TestMain(m *testing.M) {
	autopilotgate.SetPlatform("darwin")
	// A Windows station offers no restricted ships, so the restricted tests stand on a Mac.
	computer.SetGOOS("darwin")
	os.Exit(m.Run())
}

// shipOps answers for one ship's session and counts the windows opened in it.
type shipOps struct {
	sessionhost.Ops
	options map[string]string
	opened  int
}

func (o *shipOps) ReadSessionOption(_ context.Context, _, name string) (string, error) {
	return o.options[name], nil
}

func (o *shipOps) ReadSessionEnv(context.Context, string, string) (string, error) {
	return "", nil
}

func (o *shipOps) ReadSession(context.Context, string) (sessionhost.Session, error) {
	return sessionhost.Session{}, nil
}

func (o *shipOps) StartPane(context.Context, string, sessionhost.PaneSpec) (sessionhost.PaneID, error) {
	o.opened++
	return "%1", nil
}

type gateRig struct {
	l        *launcher.Launcher
	ops      *shipOps
	home     string
	work     string
	gotBoats []string // the harness each gate was asked about
}

func newGateRig(t *testing.T, shipHarness string) *gateRig {
	t.Helper()
	r := &gateRig{home: t.TempDir(), work: t.TempDir()}
	testexe.SetHome(t, t.TempDir())
	env := map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir(), "COPILOT_HOME": t.TempDir(), "CODEX_HOME": t.TempDir()}
	fleet := config.Fleet{Key: "harbor", Name: "Harbor", SearchRoots: []string{r.work}}
	for _, h := range []string{"claude", "codex", "copilot"} {
		fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: h, Executable: "/nonexistent/" + h, Found: true, Env: env})
	}
	cfg := &config.Config{Fleets: []config.Fleet{fleet}}
	r.ops = &shipOps{options: map[string]string{"fleet": "harbor", "harness": shipHarness, "dir": r.work}}
	r.l = &launcher.Launcher{Tmux: "tmux", Ops: r.ops, Home: r.home, Config: func() *config.Config { return cfg }}
	// A Windows host need not have Git for these rows to launch Claude.
	launcher.SetHost(r.l, "", func(p string) bool { return strings.HasSuffix(strings.ReplaceAll(p, "/", `\`), `\Git\bin\bash.exe`) })
	return r
}

func (r *gateRig) boat(harness string) launcher.CrewRequest {
	return launcher.CrewRequest{Session: "alpha", Name: "boat", Harness: harness, Dir: r.work, Prompt: "go", Autopilot: true}
}

func (r *gateRig) wantStop(t *testing.T, err error, platformName string) {
	t.Helper()
	if err == nil {
		t.Fatal("LaunchCrew = nil, want a refusal")
	}
	msg := strings.ToLower(err.Error())
	if !regexp.MustCompile(`\b` + strings.ToLower(platformName) + `\b`).MatchString(msg) {
		t.Errorf("refusal %q does not name the platform %s", err, platformName)
	}
	for _, want := range []string{"harbor", "copilot", "stop", "say why", "relaunch", "another harness", "without autopilot"} {
		if !strings.Contains(msg, strings.ToLower(want)) {
			t.Errorf("refusal %q does not say %q", err, want)
		}
	}
	if strings.Contains(msg, "proven") {
		t.Errorf("refusal %q talks of proven guards, want the missing acceptance", err)
	}
	if len(r.gotBoats) != 1 || r.gotBoats[0] != "copilot" {
		t.Errorf("the gate was asked about %q, want the boat's own harness copilot, once", r.gotBoats)
	}
	if r.ops.opened != 0 {
		t.Errorf("a refused boat opened %d windows", r.ops.opened)
	}
}

func TestAnAutopilotBoatWithoutAcceptanceTellsTheLeadToStop(t *testing.T) {
	cases := []struct {
		name, shipHarness string
		ask               func(t *testing.T, r *gateRig) launcher.CrewRequest
	}{
		{"a Claude ship's Copilot boat", "claude", func(_ *testing.T, r *gateRig) launcher.CrewRequest { return r.boat("copilot") }},
		{"the ship's own harness by default", "copilot", func(_ *testing.T, r *gateRig) launcher.CrewRequest { return r.boat("") }},
		{"a member locked to Copilot", "claude", func(t *testing.T, r *gateRig) launcher.CrewRequest {
			dir := filepath.Join(r.work, ".commodore", "crew")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			text := "---\nname: coder\nrole: implementer\npick-me-when: Pick coder.\nharness: copilot\n---\n\nWork as coder.\n"
			if err := os.WriteFile(filepath.Join(dir, "coder.md"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			req := r.boat("")
			req.Member = "coder"
			return req
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newGateRig(t, c.shipHarness)
			r.l.AutopilotGate = func(fleet config.Fleet, harness string) error {
				r.gotBoats = append(r.gotBoats, harness)
				// Another platform than the pinned one shows the text takes it from the refusal.
				return &autopilotgate.AcceptanceRefusal{Fleet: fleet.Key, Harness: harness, Platform: "windows"}
			}
			err := r.l.LaunchCrew(c.ask(t, r))
			r.wantStop(t, err, "Windows")
		})
	}
}

func TestAScoutsBoatWithoutAcceptanceTellsTheLeadToStop(t *testing.T) {
	r := newGateRig(t, "claude")
	r.l.ScoutGate = func(fleet config.Fleet, harness string) error {
		r.gotBoats = append(r.gotBoats, harness)
		return autopilotgate.CheckScout(r.home, fleet, harness)
	}
	r.l.AutopilotGate = func(config.Fleet, string) error { return nil }
	req := r.boat("copilot")
	req.Scout = true

	r.wantStop(t, r.l.LaunchCrew(req), "(mac|darwin)")
}

// A harness with nothing to accept is refused for its unproven guard, in the words it always had.
func TestABoatRefusedForAnUnprovenGuardStillSaysSo(t *testing.T) {
	cases := []struct {
		name  string
		scout bool
		want  string
	}{
		{"autopilot", false, "guard and advisor are proven"},
		{"scout", true, "scout guard is proven"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newGateRig(t, "claude")
			r.l.AutopilotGate = func(fleet config.Fleet, harness string) error {
				return autopilotgate.CheckQuiet(r.home, fleet, harness)
			}
			r.l.ScoutGate = func(fleet config.Fleet, harness string) error {
				return autopilotgate.CheckScout(r.home, fleet, harness)
			}
			req := r.boat("claude")
			req.Scout = c.scout

			err := r.l.LaunchCrew(req)

			var refused *autopilotgate.Refusal
			var scout *autopilotgate.ScoutRefusal
			if !errors.As(err, &refused) && !errors.As(err, &scout) {
				t.Fatalf("LaunchCrew = %v, want the gate's refusal", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("refusal %q does not say %q", err, c.want)
			}
			if r.ops.opened != 0 {
				t.Errorf("a refused boat opened %d windows", r.ops.opened)
			}
		})
	}
}
