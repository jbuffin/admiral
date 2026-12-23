// A tmux server Admiral starts, and its setup terminal, carry no Claude Code session's variables.
package sessionhost

import (
	"context"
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

func envLines(dump string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(dump, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	return env
}

func TestAServerAdmiralStartsHoldsNoClaudeSessionVars(t *testing.T) {
	ways := map[string]func(t *testing.T) (sock string){
		"the host": func(t *testing.T) string {
			h, _ := testHost(t)
			return h.sock
		},
		"a session start": func(t *testing.T) string {
			_, sock := tmuxRig(t, needTmux(t))
			if err := NewServer(needTmux(t), sock).StartSession(SessionSpec{Name: "work-1", Dir: t.TempDir(), Argv: []string{"sleep", "60"}}); err != nil {
				t.Fatalf("StartSession: %v", err)
			}
			return sock
		},
		"the setup terminal": func(t *testing.T) string {
			home, _ := tmuxRig(t, needTmux(t))
			h := hostOver(tmuxOps{tmux: needTmux(t), home: home})
			if err := StartSetup(context.Background(), h, nil, []string{"sleep", "60"}); err != nil {
				t.Fatalf("StartSetup: %v", err)
			}
			return socketIn(home)
		},
	}
	for name, start := range ways {
		t.Run(name, func(t *testing.T) {
			clearClaudeSessionVars(t)
			for _, k := range claudeSessionVars {
				t.Setenv(k, "admiral-env")
			}
			t.Setenv("CLAUDE_CONFIG_DIR", "/engineer/claude")
			t.Setenv("ENGINEER_VAR", "engineer-says")

			sock := start(t)

			out, err := exec.Command(needTmux(t), "-S", sock, "show-environment", "-g").Output()
			if err != nil {
				t.Fatalf("show-environment -g: %v", err)
			}
			env := envLines(string(out))
			for _, k := range claudeSessionVars {
				if v, ok := env[k]; ok {
					t.Errorf("the server's global environment has %s=%q, want it unset", k, v)
				}
			}
			for k, want := range map[string]string{"CLAUDE_CONFIG_DIR": "/engineer/claude", "ENGINEER_VAR": "engineer-says"} {
				if env[k] != want {
					t.Errorf("the server's global environment has %s=%q, want the engineer's %q", k, env[k], want)
				}
			}
		})
	}
}

func TestSetupTerminalGetsNoClaudeSessionVarsFromARunningServer(t *testing.T) {
	tmux := needTmux(t)
	clearClaudeSessionVars(t)
	home, _ := tmuxRig(t, tmux)
	sock := socketIn(home)
	if err := NewServer(tmux, sock).StartSession(SessionSpec{Name: "work-1", Dir: home, Argv: []string{"sleep", "60"}}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	for _, k := range claudeSessionVars {
		if out, err := exec.Command(tmux, "-S", sock, "set-environment", "-g", k, "server-global").CombinedOutput(); err != nil {
			t.Fatalf("set-environment -g %s: %v: %s", k, err, out)
		}
	}
	dump := filepath.Join(home, "setup.env")
	script := `env >"$0"; "$1" -S "$2" wait-for -S dumped; exec sleep 60`

	if err := StartSetup(context.Background(), hostOver(tmuxOps{tmux: tmux, home: home}), nil,
		[]string{"/bin/sh", "-c", script, dump, tmux, sock}); err != nil {
		t.Fatalf("StartSetup: %v", err)
	}

	if out, err := exec.CommandContext(t.Context(), tmux, "-S", sock, "wait-for", "dumped").CombinedOutput(); err != nil {
		t.Fatalf("waiting for the setup terminal: %v: %s", err, out)
	}
	b, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	env := envLines(string(b))
	for _, k := range claudeSessionVars {
		if v, ok := env[k]; ok {
			t.Errorf("the setup terminal got %s=%q, want it unset", k, v)
		}
	}
}
