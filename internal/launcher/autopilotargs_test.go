package launcher

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A caller's machine, fixed so no case depends on this one's.
func argsCtx() ArgsContext {
	return ArgsContext{Home: "/Users/x", AdmiralHome: "/Users/x/state/admiral"}
}

func argsPass(t *testing.T, ctx ArgsContext, name, harness string, dock, args []string) {
	t.Helper()
	if err := AutopilotArgs(ctx, harness, dock, args); err != nil {
		t.Errorf("%s: %s %q (dock %q) refused: %v", name, harness, args, dock, err)
	}
}

// argsRefused asserts a refusal whose message carries every one of want.
func argsRefused(t *testing.T, ctx ArgsContext, name, harness string, dock, args []string, want ...string) {
	t.Helper()
	err := AutopilotArgs(ctx, harness, dock, args)
	if err == nil {
		t.Errorf("%s: %s %q (dock %q) not refused", name, harness, args, dock)
		return
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%s: error %q does not name %q", name, err, w)
		}
	}
}

func TestAutopilotArgs(t *testing.T) {
	t.Parallel()
	auto := []string{"--permission-mode", "auto"}
	plan := []string{"--permission-mode=plan"}

	passes := []struct {
		name    string
		harness string
		dock    []string
		args    []string
	}{
		{"empty", "claude", nil, nil},
		{"model joined", "claude", nil, []string{"--model=opus"}},
		{"disallowedTools two values", "claude", nil, []string{"--disallowedTools", "Edit(/x/**)", "NotebookEdit(/x/**)"}},
		{"disallowed-tools alias", "claude", nil, []string{"--disallowed-tools", "Edit(/x/**)"}},
		{"disallowedTools then model", "claude", nil, []string{"--disallowedTools", "Edit(/x/**)", "--model", "opus"}},
		{"all together", "claude", nil, []string{"--model", "opus", "--advisor", "opus", "--effort", "high"}},
		{"mode equal to the dock's", "claude", auto, []string{"--permission-mode", "auto"}},
		{"mode stricter than an auto dock: plan", "claude", auto, []string{"--permission-mode", "plan"}},
		{"mode of a later dock value wins", "claude", []string{"--permission-mode", "bypassPermissions", "--permission-mode", "plan"}, []string{"--permission-mode", "plan"}},
		{"no dock mode: plan", "claude", nil, []string{"--permission-mode", "plan"}},
		{"no dock mode: manual", "claude", nil, []string{"--permission-mode", "manual"}},

		{"codex -m", "codex", nil, []string{"-m", "x"}},
		{"dock args of other flags are ignored", "claude", []string{"--model", "x"}, []string{"--permission-mode", "plan"}},
		{"disallowedTools when the dock sets other flags", "claude", []string{"--model", "x"}, []string{"--disallowedTools", "Edit(/x/**)"}},

		{"codex -s read-only", "codex", nil, []string{"-s", "read-only"}},
		{"codex -sread-only", "codex", nil, []string{"-sread-only"}},
		{"codex -c effort", "codex", nil, []string{"-c", "model_reasoning_effort=high"}},
		{"codex -c key with spaces and quotes", "codex", nil, []string{"-c", ` "model_reasoning_effort" =high`}},

		{"copilot --reasoning-effort", "copilot", nil, []string{"--reasoning-effort", "high"}},
		{"copilot --deny-tool several", "copilot", nil, []string{"--deny-tool", "shell(rm)", "write"}},
		{"codex sandbox workspace-write", "codex", nil, []string{"--sandbox", "workspace-write"}},
		{"copilot allow-all-tools", "copilot", nil, []string{"--allow-all-tools"}},
	}
	for _, tc := range passes {
		argsPass(t, argsCtx(), tc.name, tc.harness, tc.dock, tc.args)
	}

	refused := []struct {
		name    string
		harness string
		dock    []string
		args    []string
		value   string // the text the error must carry
	}{
		{"unknown flag", "claude", nil, []string{"--dangerously-skip-permissions"}, "--dangerously-skip-permissions"},
		{"add-dir is not on claude's list", "claude", nil, []string{"--add-dir", "/x"}, "--add-dir"},
		{"model with no value", "claude", nil, []string{"--model"}, "--model"},
		{"stray value", "claude", nil, []string{"opus"}, "opus"},
		{"stray value after a value flag", "claude", nil, []string{"--model", "opus", "extra"}, "extra"},
		{"dash-led token ends disallowedTools", "claude", nil, []string{"--disallowedTools", "Edit(/x/**)", "--dangerously-skip-permissions"}, "--dangerously-skip-permissions"},
		{"model takes no dash-led value", "claude", nil, []string{"--model", "--dangerously-skip-permissions"}, "--dangerously-skip-permissions"},
		{"model joined dash-led value", "claude", nil, []string{"--model=-x"}, "-x"},
		{"disallowedTools over a dock's list", "claude", []string{"--disallowedTools", "Bash"}, []string{"--disallowedTools", "Edit(/x/**)"}, "--disallowedTools"},
		{"mode default is not a claude mode", "claude", nil, []string{"--permission-mode", "default"}, "default"},
		{"auto dock: bypassPermissions", "claude", auto, []string{"--permission-mode", "bypassPermissions"}, "bypassPermissions"},
		{"plan dock: manual is looser", "claude", plan, []string{"--permission-mode", "manual"}, "manual"},
		{"no dock mode: auto", "claude", nil, []string{"--permission-mode", "auto"}, "auto"},
		{"unknown mode", "claude", auto, []string{"--permission-mode", "bogus"}, "bogus"},
		{"last dock mode is the baseline", "claude", []string{"--permission-mode", "plan", "--permission-mode", "auto"}, []string{"--permission-mode", "bypassPermissions"}, "bypassPermissions"},

		{"codex config other key", "codex", nil, []string{"-c", "model_reasoning_effort.x=1"}, "model_reasoning_effort.x=1"},
		{"codex config approval policy", "codex", nil, []string{"-c", "approval_policy=never"}, "approval_policy=never"},
		{"codex does not take claude's flags", "codex", nil, []string{"--effort", "high"}, "--effort"},

		{"copilot allow-tool", "copilot", nil, []string{"--allow-tool", "shell(gh pr)"}, "--allow-tool"},
		{"copilot allow-tool joined", "copilot", nil, []string{"--allow-tool=shell(gh pr)"}, "--allow-tool"},
		{"copilot allow-tool over a dock's", "copilot", []string{"--allow-tool=shell(gh pr)"}, []string{"--allow-tool=shell(git push)"}, "--allow-tool"},
	}
	for _, tc := range refused {
		argsRefused(t, argsCtx(), tc.name, tc.harness, tc.dock, tc.args, tc.value)
	}
}

// A joined value is named once in the refusal.
func TestAutopilotArgs_JoinedValueNamedOnce(t *testing.T) {
	t.Parallel()
	err := AutopilotArgs(argsCtx(), "claude", nil, []string{"--permission-mode=bypassPermissions"})
	if err == nil || strings.Count(err.Error(), "bypassPermissions") != 1 {
		t.Errorf("error %v should name bypassPermissions once", err)
	}
}

var copilotDenied = []string{"shell(git push:*)", "shell(gh pr merge:*)", "shell(gh pr create:*)", "shell(gh api:*)", "shell(gh issue:*)"}

// The flag sets the teammate driver sends.
func TestAutopilotArgs_PinnedSets(t *testing.T) {
	t.Parallel()
	const team = "/Users/x/.claude/teams/run"
	codexConfig := []string{"-m", "gpt-5", "-c", `model_reasoning_effort="high"`, "-c", `shell_environment_policy.set.AGENT_TEAM_SECRET_BACKEND="keychain"`, "-a", "never"}
	cases := []struct {
		name, harness string
		args          []string
	}{
		{"codex writer", "codex", append([]string{"-s", "workspace-write", "-c", "sandbox_workspace_write.network_access=true", "--add-dir", team + "/reports"}, codexConfig...)},
		{"codex read-only", "codex", append([]string{"-s", "read-only", "-c", "sandbox_workspace_write.network_access=true"}, codexConfig...)},
		{"copilot writer", "copilot", slices.Concat(
			[]string{"--no-ask-user", "--allow-all-tools", "--available-tools", "bash", "view", "edit", "create", "glob", "grep", "--deny-tool"}, copilotDenied,
			[]string{"--reasoning-effort", "high", "--add-dir", team, "--add-dir", "/Users/x/.claude/plugins/cache/scripts", "--model", "gpt-5"})},
		// Invented: no read-only Copilot set goes through Admiral yet.
		{"copilot read-only", "copilot", slices.Concat(
			[]string{"--no-ask-user", "--allow-all-tools", "--available-tools", "view", "glob", "grep", "--deny-tool"}, copilotDenied,
			[]string{"--add-dir", team})},
	}
	for _, c := range cases {
		argsPass(t, argsCtx(), c.name, c.harness, nil, c.args)
	}
}

func TestAutopilotArgs_Codex(t *testing.T) {
	t.Parallel()
	ctx := argsCtx()
	for _, c := range []struct {
		name       string
		dock, args []string
	}{
		{"on-request", nil, []string{"-a", "on-request"}},
		{"never, joined long form", nil, []string{"--ask-for-approval=never"}},
		{"workspace-write over a dock that configures workspace-write", []string{"-c", `sandbox_mode="workspace-write"`}, []string{"-s", "workspace-write"}},
		{"read-only over a read-only dock config", []string{"-c", `sandbox_mode="read-only"`}, []string{"-s", "read-only"}},
		{"read-only over a profile dock", []string{"-p", "work"}, []string{"-s", "read-only"}},
	} {
		argsPass(t, ctx, c.name, "codex", c.dock, c.args)
	}

	for _, c := range []struct {
		name       string
		dock, args []string
		want       []string
	}{
		{"danger-full-access", nil, []string{"-s", "danger-full-access"}, []string{"danger-full-access"}},
		{"bypass flag", nil, []string{"--dangerously-bypass-approvals-and-sandbox"}, []string{"--dangerously-bypass-approvals-and-sandbox"}},
		{"untrusted approval", nil, []string{"-a", "untrusted"}, []string{"untrusted"}},
		{"a retired approval value", nil, []string{"--ask-for-approval", "on-failure"}, []string{"on-failure"}},
		{"approval policy by -c", nil, []string{"-c", "approval_policy=never"}, []string{"approval_policy"}},
		{"sandbox mode by -c", nil, []string{"-c", `sandbox_mode="danger-full-access"`}, []string{"sandbox_mode"}},
		{"writable roots", nil, []string{"-c", `sandbox_workspace_write.writable_roots=["/"]`}, []string{"writable_roots"}},
		{"another shell env key", nil, []string{"-c", "shell_environment_policy.set.PATH=x"}, []string{"shell_environment_policy.set.PATH"}},
		{"shell env inherit", nil, []string{"-c", "shell_environment_policy.inherit=all"}, []string{"inherit"}},
		{"notify", nil, []string{"-c", `notify=["x"]`}, []string{"notify"}},
		{"hooks", nil, []string{"-c", "hooks.stop=[]"}, []string{"hooks.stop"}},
		{"dash-led model", nil, []string{"-m", "--yolo"}, []string{"--yolo"}},
		{"dash-led add-dir", nil, []string{"--add-dir", "--yolo"}, []string{"--yolo"}},

		{"on-request over an untrusted dock", []string{"-c", `approval_policy="untrusted"`}, []string{"-a", "on-request"}, []string{"on-request"}},
		{"network over a dock that turns it off", []string{"-c", "sandbox_workspace_write.network_access=false"}, []string{"-c", "sandbox_workspace_write.network_access=true"}, []string{"network_access"}},

		// codex refuses a repeated -s, -a or -m.
		{"sandbox over the dock's", []string{"--sandbox=workspace-write"}, []string{"-s", "read-only"}, []string{"dock", "read-only"}},
		{"approval over the dock's", []string{"--ask-for-approval", "on-request"}, []string{"-a", "never"}, []string{"dock", "never"}},
		{"model over the dock's", []string{"--model", "x"}, []string{"-m", "gpt-z"}, []string{"dock", "gpt-z"}},
		{"model over the dock's joined short form", []string{"-mx"}, []string{"--model", "gpt-z"}, []string{"dock", "gpt-z"}},

		{"workspace-write over a read-only dock config", []string{"-c", `sandbox_mode="read-only"`}, []string{"-s", "workspace-write"}, []string{"workspace-write"}},
		{"workspace-write over a joined read-only dock config", []string{"--config=sandbox_mode=read-only"}, []string{"-s", "workspace-write"}, []string{"workspace-write"}},
		{"workspace-write over a -p dock", []string{"-p", "work"}, []string{"-s", "workspace-write"}, []string{"workspace-write"}},
		{"workspace-write over a --profile= dock", []string{"--profile=work"}, []string{"-s", "workspace-write"}, []string{"workspace-write"}},
		{"never over a dock's approval policy", []string{"-c", `approval_policy="on-request"`}, []string{"-a", "never"}, []string{"never"}},
		{"never over a profile dock", []string{"--profile", "work"}, []string{"-a", "never"}, []string{"never"}},
	} {
		argsRefused(t, ctx, c.name, "codex", c.dock, c.args, c.want...)
	}
}

func TestAutopilotArgs_CodexNetworkAccess(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"true", "false"} {
		argsPass(t, argsCtx(), v, "codex", nil, []string{"-c", "sandbox_workspace_write.network_access=" + v})
	}
	argsRefused(t, argsCtx(), "not a boolean", "codex", nil, []string{"-c", "sandbox_workspace_write.network_access=maybe"}, "maybe")
}

func TestAutopilotArgs_AddDir(t *testing.T) {
	t.Parallel()
	ctx := argsCtx()
	harnesses := []string{"codex", "copilot"}
	refuse := func(ctx ArgsContext, name, harness, dir string) {
		t.Helper()
		argsRefused(t, ctx, name, harness, nil, []string{"--add-dir", dir}, "--add-dir", dir)
	}
	pass := func(ctx ArgsContext, name, harness, dir string) {
		t.Helper()
		argsPass(t, ctx, name, harness, nil, []string{"--add-dir", dir})
	}

	for _, h := range harnesses {
		for name, dir := range map[string]string{
			"root": "/", "home": "/Users/x", "an ancestor of home": "/Users", "the data volume": "/System/Volumes/Data",
			"another volume": "/Volumes/x", "outside home": "/opt/work", "a sibling sharing home's prefix": "/Users/xy/team",
			"home's ancestor in another case": "/USERS", "relative": "team/run", "dot-dot": "/Users/x/team/../.ssh",
			"not clean":          "/Users/x/./team",
			"windows drive root": `C:\`, "windows drive": "C:", "UNC share": `\\server\share`, "windows device path": `\\?\C:\Users\x\team`,
			"admiral home": "/Users/x/state/admiral", "inside admiral home": "/Users/x/state/admiral/bin", "an ancestor of admiral home": "/Users/x/state",
			"ssh": "/Users/x/.ssh", "inside ssh": "/Users/x/.ssh/keys",
			"a trailing dot": "/Users/x/.ssh.", "a stream suffix": "/Users/x/.ssh::$INDEX_ALLOCATION",
			"claude's config dir": "/Users/x/.claude",
		} {
			refuse(ctx, name, h, dir)
		}
		pass(ctx, "a subdir of claude's config dir", h, "/Users/x/.claude/teams/run")
		pass(ctx, "a plain dir under home", h, "/Users/x/work/reports")

		noHome := ctx
		noHome.Home = ""
		refuse(noHome, "no home known", h, "/Users/x/work/reports")
	}

	// The boat's own harness dir is closed all the way down; another's only itself and above.
	for _, c := range []struct{ harness, own, other string }{
		{"codex", "/Users/x/.codex", "/Users/x/.copilot"},
		{"copilot", "/Users/x/.copilot", "/Users/x/.codex"},
	} {
		refuse(ctx, "own identity dir", c.harness, c.own)
		refuse(ctx, "inside own identity dir", c.harness, c.own+"/hooks")
		refuse(ctx, "another harness's identity dir", c.harness, c.other)
		pass(ctx, "a subdir of another harness's identity dir", c.harness, c.other+"/scratch")
	}

	for _, c := range []struct{ harness, variable string }{{"codex", "CODEX_HOME"}, {"copilot", "COPILOT_HOME"}} {
		for _, value := range []string{"/Users/x/dots/own", "~/dots/own"} {
			set := ctx
			set.DockEnv = map[string]string{c.variable: value}
			refuse(set, c.variable+"="+value, c.harness, "/Users/x/dots/own")
			refuse(set, "inside "+c.variable+"="+value, c.harness, "/Users/x/dots/own/hooks")
			refuse(set, "above "+c.variable+"="+value, c.harness, "/Users/x/dots")
		}
	}

	fleet := ctx
	fleet.FleetDirs = []string{"/Users/x/cfg/claude-personal"}
	for _, h := range harnesses {
		refuse(fleet, "a fleet dock's config dir", h, "/Users/x/cfg/claude-personal")
		refuse(fleet, "above a fleet dock's config dir", h, "/Users/x/cfg")
		pass(fleet, "the team dir under a fleet dock's config dir", h, "/Users/x/cfg/claude-personal/teams/run")
	}
}

// Symlinks only show on a real disk, and the home itself is reached through one, as macOS temp dirs are.
func TestAutopilotArgs_AddDirSymlinks(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	target, home := filepath.Join(tmp, "real"), filepath.Join(tmp, "home")
	for _, d := range []string{"team", ".ssh", ".admiral"} {
		if err := os.MkdirAll(filepath.Join(target, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		home: target, filepath.Join(target, "toroot"): "/", filepath.Join(target, "above"): tmp,
		filepath.Join(target, "keys"): filepath.Join(target, ".ssh"), filepath.Join(target, "state"): filepath.Join(target, ".admiral"),
	} {
		if err := os.Symlink(to, link); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	ctx := ArgsContext{Home: home, AdmiralHome: filepath.Join(home, ".admiral")}
	for _, h := range []string{"codex", "copilot"} {
		argsPass(t, ctx, "an existing dir", h, nil, []string{"--add-dir", filepath.Join(home, "team")})
		for _, link := range []string{"toroot", "above", "keys", "state"} {
			argsRefused(t, ctx, "symlink "+link, h, nil, []string{"--add-dir", filepath.Join(home, link)}, "--add-dir", filepath.Join(home, link))
		}
	}
}

// A boat may be given a dir it then creates, so links resolve up to the part that exists.
func TestAutopilotArgs_AddDirNewNameUnderALink(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"keys": filepath.Join(home, ".ssh"), "dangling": filepath.Join(home, ".ssh", "gone")} {
		if err := os.Symlink(to, filepath.Join(home, link)); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	ctx := ArgsContext{Home: home, AdmiralHome: filepath.Join(home, ".admiral")}
	argsPass(t, ctx, "a new name", "codex", nil, []string{"--add-dir", filepath.Join(home, "new", "deeper")})
	for _, dir := range []string{filepath.Join(home, "keys", "new"), filepath.Join(home, "dangling")} {
		argsRefused(t, ctx, "through a link", "codex", nil, []string{"--add-dir", dir}, "--add-dir", dir)
	}
}

func TestAutopilotArgs_AddDirIgnoresCase(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("paths are case-sensitive here")
	}
	for _, dir := range []string{"/Users/x/.SSH", "/Users/x/State/Admiral/bin", "/Users/x/.Claude"} {
		for _, h := range []string{"codex", "copilot"} {
			argsRefused(t, argsCtx(), "case-folded", h, nil, []string{"--add-dir", dir}, "--add-dir", dir)
		}
	}
}

func TestAutopilotArgs_Copilot(t *testing.T) {
	t.Parallel()
	ctx := argsCtx()
	listed := []string{"--available-tools", "view", "glob", "--model", "x"}
	joined := []string{"--available-tools=view,glob"}
	for _, c := range []struct {
		name       string
		dock, args []string
	}{
		{"no-ask-user", nil, []string{"--no-ask-user"}},
		{"joined available-tools", nil, []string{"--available-tools=view"}},
		{"within the dock's list", listed, []string{"--available-tools", "view", "glob"}},
		{"within the dock's joined list", joined, []string{"--available-tools", "view", "glob"}},
	} {
		argsPass(t, ctx, c.name, "copilot", c.dock, c.args)
	}

	for _, c := range []struct {
		name       string
		dock, args []string
		want       string
	}{
		{"bare available-tools", nil, []string{"--available-tools"}, "--available-tools"},
		{"available-tools shell", nil, []string{"--available-tools", "view", "shell"}, "shell"},
		{"available-tools write", nil, []string{"--available-tools=write"}, "write"},
		{"outside the dock's list", listed, []string{"--available-tools", "view", "edit"}, "edit"},
		{"outside the dock's joined list", joined, []string{"--available-tools", "bash"}, "bash"},
		{"bare deny-tool", nil, []string{"--deny-tool", "--allow-all-tools"}, "--deny-tool"},
		{"dash-led deny-tool", nil, []string{"--deny-tool=-x"}, "-x"},
		{"dash-led model", nil, []string{"--model", "--yolo"}, "--yolo"},
		{"dash-led effort", nil, []string{"--reasoning-effort=--yolo"}, "--yolo"},
		{"dash-led add-dir", nil, []string{"--add-dir", "--yolo"}, "--yolo"},
		{"allow-all", nil, []string{"--allow-all"}, "--allow-all"},
		{"yolo", nil, []string{"--yolo"}, "--yolo"},
		{"allow-all-paths", nil, []string{"--allow-all-paths"}, "--allow-all-paths"},
		{"allow-all-urls", nil, []string{"--allow-all-urls"}, "--allow-all-urls"},
		{"allow-url joined", nil, []string{"--allow-url=github.com"}, "--allow-url"},
		{"a value on allow-all-tools", nil, []string{"--allow-all-tools", "yes"}, "yes"},
		{"a value on no-ask-user", nil, []string{"--no-ask-user=false"}, "--no-ask-user"},
	} {
		argsRefused(t, ctx, c.name, "copilot", c.dock, c.args, c.want)
	}
}
