// No ship, crew boat or fleet chat pane gets another Claude Code session's variables.
package launcher

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

var claudeSessionVars = []string{"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_BRIDGE_SESSION_ID",
	"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN"}

// The test run may itself be inside Claude Code.
func clearClaudeSessionVars(t *testing.T) {
	t.Helper()
	for _, k := range claudeSessionVars {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
}

func setClaudeSessionVars(t *testing.T, value string) {
	t.Helper()
	for _, k := range claudeSessionVars {
		t.Setenv(k, value)
	}
}

func poisonServer(t *testing.T, tmux, sock string) {
	t.Helper()
	for _, k := range claudeSessionVars {
		if out, err := exec.Command(tmux, "-S", sock, "set-environment", "-g", k, "server-global").CombinedOutput(); err != nil {
			t.Fatalf("set-environment -g %s: %v: %s", k, err, out)
		}
	}
}

func wantNoClaudeSessionVars(t *testing.T, pane string, env map[string]string) {
	t.Helper()
	for _, k := range claudeSessionVars {
		if v, ok := env[k]; ok {
			t.Errorf("the %s got %s=%q, want it unset", pane, k, v)
		}
	}
}

// shipAndBoat launches a Claude ship and a crew boat of it, and returns what each harness saw.
func (p *pinRig) shipAndBoat(t *testing.T) (ship, boat map[string]string) {
	t.Helper()
	out, err := p.l.Launch(p.justRequest())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	ship = p.recorded(t, "claude")
	if err := p.l.LaunchCrew(CrewRequest{Session: out.Session, Name: "scout", Dir: p.work, Prompt: "boat job"}); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	return ship, p.recorded(t, "claude")
}

func TestShipAndCrewBoatGetNoClaudeSessionVarsFromAdmiralsEnvironment(t *testing.T) {
	clearClaudeSessionVars(t)
	t.Setenv("ENGINEER_VAR", "engineer-says")
	t.Setenv("CLAUDE_CODE_AUTO_COMPACT_WINDOW", "123456")
	p := newPinRig(t, nil)
	p.ship(t) // starts the server while the environment is clean, so only the launch can leak below
	setClaudeSessionVars(t, "admiral-env")

	ship, boat := p.shipAndBoat(t)

	for pane, env := range map[string]map[string]string{"ship": ship, "crew boat": boat} {
		wantNoClaudeSessionVars(t, pane, env)
		for k, want := range map[string]string{"ENGINEER_VAR": "engineer-says", "CLAUDE_CODE_AUTO_COMPACT_WINDOW": "123456"} {
			if env[k] != want {
				t.Errorf("the %s got %s=%q, want the engineer's %q", pane, k, env[k], want)
			}
		}
	}
}

func TestShipAndCrewBoatGetNoClaudeSessionVarsFromARunningServer(t *testing.T) {
	clearClaudeSessionVars(t)
	p := newPinRig(t, nil)
	p.ship(t)
	poisonServer(t, p.l.Tmux, p.l.Socket)

	ship, boat := p.shipAndBoat(t)

	wantNoClaudeSessionVars(t, "ship", ship)
	wantNoClaudeSessionVars(t, "crew boat", boat)
}

func TestASessionVarTheDockSetsReachesTheShipAndItsCrewBoat(t *testing.T) {
	clearClaudeSessionVars(t)
	setClaudeSessionVars(t, "admiral-env")
	p := newPinRig(t, map[string]string{"CLAUDE_CODE_CHILD_SESSION": "dock-says"})

	ship, boat := p.shipAndBoat(t)

	for pane, env := range map[string]map[string]string{"ship": ship, "crew boat": boat} {
		if got := env["CLAUDE_CODE_CHILD_SESSION"]; got != "dock-says" {
			t.Errorf("the %s got CLAUDE_CODE_CHILD_SESSION=%q, want the dock env's %q", pane, got, "dock-says")
		}
	}
}

func TestFleetChatGetsNoClaudeSessionVars(t *testing.T) {
	for name, poison := range map[string]func(*testing.T, *chatRun){
		"from Admiral's environment": func(t *testing.T, _ *chatRun) { setClaudeSessionVars(t, "admiral-env") },
		"from a running server":      func(t *testing.T, c *chatRun) { poisonServer(t, c.tmux, c.sock) },
	} {
		t.Run(name, func(t *testing.T) {
			clearClaudeSessionVars(t)
			c := newChatRun(t)
			poison(t, c)

			_, dump := c.start(t)

			env := map[string]string{}
			for _, line := range strings.Split(dump, "\n") {
				if k, v, ok := strings.Cut(line, "="); ok {
					env[k] = v
				}
			}
			wantNoClaudeSessionVars(t, "fleet chat", env)
		})
	}
}
