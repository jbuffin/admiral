// No ship, crew boat or fleet chat pane gets another Claude Code session's variables.
package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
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
	p := newPinRig(t, nil)
	p.ship(t) // starts the server while the environment is clean, so only the launch can carry what is set below
	setClaudeSessionVars(t, "admiral-env")
	t.Setenv("ENGINEER_VAR", "engineer-says")
	t.Setenv("CLAUDE_CODE_AUTO_COMPACT_WINDOW", "123456")

	ship, boat := p.shipAndBoat(t)

	if ship["ADMIRAL_SHIP"] == "" || !strings.HasPrefix(ship["PATH"], filepath.Join(p.l.Home, "bin")+string(os.PathListSeparator)) {
		t.Errorf("the ship got ADMIRAL_SHIP=%q PATH=%q, want the launch's own", ship["ADMIRAL_SHIP"], ship["PATH"])
	}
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

			wantNoClaudeSessionVars(t, "fleet chat", envOfDump(dump))
		})
	}
}

func TestASessionVarTheDockSetsReachesTheFleetChat(t *testing.T) {
	clearClaudeSessionVars(t)
	c := newChatRun(t)
	setClaudeSessionVars(t, "admiral-env")
	c.l.Config().Fleets[0].Harnesses[0].Env = map[string]string{"CLAUDE_CODE_CHILD_SESSION": "dock-says"}

	_, dump := c.start(t)

	if got := envOfDump(dump)["CLAUDE_CODE_CHILD_SESSION"]; got != "dock-says" {
		t.Errorf("the fleet chat got CLAUDE_CODE_CHILD_SESSION=%q, want the dock env's %q", got, "dock-says")
	}
}

func envOfDump(dump string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(dump, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	return env
}

// A tmux server keeps the environment it was started with, a Claude folder included.
func TestShipsAndCrewBoatsGetNoClaudeFolderOnlyARunningServerHolds(t *testing.T) {
	clearClaudeSessionVars(t)
	unsetClaudeFolder(t)
	p := newPinRig(t, nil)
	for _, h := range p.l.Config().Fleets[0].Harnesses {
		delete(h.Env, "CLAUDE_CONFIG_DIR")
	}
	p.ship(t)
	poisonClaudeFolder(t, p.l.Tmux, p.l.Socket)

	ship, boat := p.shipAndBoat(t)
	out, err := p.l.Launch(Request{Fleet: "work", Harness: "codex", Dir: p.work, Skill: Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	p.recorded(t, "codex")
	if err := p.l.LaunchCrew(CrewRequest{Session: out.Session, Name: "scout", Harness: "claude", Dir: p.work, Prompt: "boat job"}); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}

	for pane, env := range map[string]map[string]string{"ship": ship, "crew boat": boat, "Claude boat of a Codex ship": p.recorded(t, "claude")} {
		if v, ok := env["CLAUDE_CONFIG_DIR"]; ok {
			t.Errorf("the %s got CLAUDE_CONFIG_DIR=%q, want it unset", pane, v)
		}
	}
}

func TestFleetChatGetsNoClaudeFolderOnlyARunningServerHolds(t *testing.T) {
	clearClaudeSessionVars(t)
	unsetClaudeFolder(t)
	c := newChatRun(t)
	poisonClaudeFolder(t, c.tmux, c.sock)

	_, dump := c.start(t)

	if v, ok := envOfDump(dump)["CLAUDE_CONFIG_DIR"]; ok {
		t.Errorf("the fleet chat got CLAUDE_CONFIG_DIR=%q, want it unset", v)
	}
}

func unsetClaudeFolder(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
}

func poisonClaudeFolder(t *testing.T, tmux, sock string) {
	t.Helper()
	if out, err := exec.Command(tmux, "-S", sock, "set-environment", "-g", "CLAUDE_CONFIG_DIR", "server-global").CombinedOutput(); err != nil {
		t.Fatalf("set-environment -g: %v: %s", err, out)
	}
}
