package launcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

// Every fleet's harness dirs count, not only the boat's fleet's.
func TestAutopilotArgs_AddDirOtherFleetsDirs(t *testing.T) {
	home := t.TempDir()
	testexe.SetHome(t, home)
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME"} {
		t.Setenv(v, "")
	}
	dock := func(name, variable, dir string) config.Harness {
		return config.Harness{Name: name, Env: map[string]string{variable: filepath.Join(home, dir)}}
	}
	own := config.Fleet{Key: "personal", Harnesses: []config.Harness{dock("codex", "CODEX_HOME", "codex-personal")}}
	other := config.Fleet{Key: "work", Harnesses: []config.Harness{
		dock("codex", "CODEX_HOME", "codex-work"), dock("claude", "CLAUDE_CONFIG_DIR", "claude-work")}}
	ctx := ArgsContextFor(filepath.Join(home, ".admiral"), []config.Fleet{own, other}, own, "codex")
	for _, dir := range []string{"codex-work", "codex-work/rules", "claude-work"} {
		p := filepath.Join(home, dir)
		argsRefused(t, ctx, dir, "codex", nil, []string{"--add-dir", p}, "--add-dir", p)
	}
	argsPass(t, ctx, "inside another harness's dir", "codex", nil, []string{"--add-dir", filepath.Join(home, "claude-work", "teams")})
}

func TestAutopilotArgs_AddDirRunsOutsideTheSandbox(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"codex", "copilot"} {
		for _, dir := range []string{
			"/Users/x/Library", "/Users/x/Library/LaunchAgents", "/Users/x/.config", "/Users/x/.config/gh",
			"/Users/x/.local", "/Users/x/.local/bin", "/Users/x/bin", "/Users/x/bin/tools",
		} {
			argsRefused(t, argsCtx(), dir, h, nil, []string{"--add-dir", dir}, "--add-dir", dir)
		}
		for _, dir := range []string{"/Users/x/.claude-personal/teams/run", "/Users/x/.claude-personal/plugins/cache/scripts"} {
			argsPass(t, argsCtx(), "the teammate driver's "+dir, h, nil, []string{"--add-dir", dir})
		}
	}
}

// The boat's flags override config.toml, so it counts like the dock's args.
func TestAutopilotArgs_CodexConfigFile(t *testing.T) {
	t.Parallel()
	with := func(t *testing.T, body string) ArgsContext {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx := argsCtx()
		ctx.DockEnv = map[string]string{"CODEX_HOME": dir}
		return ctx
	}
	write, never := []string{"-s", "workspace-write"}, []string{"-a", "never"}
	onRequest, network := []string{"-a", "on-request"}, []string{"-c", "sandbox_workspace_write.network_access=true"}
	always := [][]string{
		{"-s", "read-only"}, {"-m", "x"}, {"-c", "model_reasoning_effort=high"}, {"-c", "sandbox_workspace_write.network_access=false"},
	}
	for _, c := range []struct {
		name, body    string
		passes, stops [][]string
	}{
		{"read-only", `sandbox_mode = "read-only"`, [][]string{never, network}, [][]string{write}},
		{"a default profile", `profile = "x"`, nil, [][]string{write, never, onRequest, network}},
		{"untrusted approval", `approval_policy = "untrusted"`, [][]string{write}, [][]string{never, onRequest}},
		{"network off", "[sandbox_workspace_write]\nnetwork_access = false", [][]string{write, never}, [][]string{network}},
		{"not TOML", `sandbox_mode = `, nil, [][]string{write, never, onRequest, network}},
		{"a wrong type", `sandbox_mode = 1`, nil, [][]string{write}},
		{"nothing stricter", `model = "gpt-5"`, [][]string{write, never, onRequest, network}, nil},
	} {
		ctx := with(t, c.body)
		for _, args := range append(c.passes, always...) {
			argsPass(t, ctx, c.name, "codex", nil, args)
		}
		for _, args := range c.stops {
			argsRefused(t, ctx, c.name, "codex", nil, args, args[1])
		}
	}
	argsRefused(t, with(t, "sandbox_mode = "), "the unreadable file is named", "codex", nil, write, "config.toml")
	// A dock's -c comes after the file, as codex applies them.
	argsPass(t, with(t, `sandbox_mode = "read-only"`), "args over the file", "codex", []string{"-c", `sandbox_mode="workspace-write"`}, write)
}

func TestAutopilotArgs_CodexNestedNetworkDock(t *testing.T) {
	t.Parallel()
	network := []string{"-c", "sandbox_workspace_write.network_access=true"}
	for _, v := range []string{"{network_access=false}", "{ network_access = false }", "{network_access="} {
		argsRefused(t, argsCtx(), v, "codex", []string{"-c", "sandbox_workspace_write=" + v}, network, "network_access")
	}
	for _, v := range []string{"{network_access=true}", "{exclude_slash_tmp=true}"} {
		argsPass(t, argsCtx(), v, "codex", []string{"-c", "sandbox_workspace_write=" + v}, network)
	}
}
