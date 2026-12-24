// What a crew boat may write, as its harness's launch flags and Codex config.toml settle it.
package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCrewAccessIsReadFromTheBoatsLaunchFlags(t *testing.T) {
	t.Parallel()
	const (
		ro      = "readonly-sandbox"
		tools   = "readonly-tools"
		writer  = "writer"
		unknown = "unknown"
	)
	const folder = "/Users/me/w" // where every boat here works, under the home /Users/me
	f := func(a ...string) []string { return a }
	deny := func(pattern ...string) []string {
		out := []string{"--disallowedTools"}
		for _, p := range pattern {
			out = append(out, "Edit("+p+")")
		}
		return out
	}
	for _, c := range []struct {
		name, harness string
		config        string // the Codex config.toml, if any
		dock, args    []string
		dockHome      string // the HOME the dock sets, if any
		want          string
	}{
		{name: "-s read-only", harness: "codex", args: f("-s", "read-only"), want: ro},
		{name: "--sandbox read-only", harness: "codex", args: f("--sandbox", "read-only"), want: ro},
		{name: "--sandbox=read-only", harness: "codex", args: f("--sandbox=read-only"), want: ro},
		{name: "-c sandbox_mode quoted", harness: "codex", args: f("-c", `sandbox_mode="read-only"`), want: ro},
		{name: "--config= sandbox_mode", harness: "codex", args: f("--config=sandbox_mode=read-only"), want: ro},
		{name: "-c other sandbox_mode", harness: "codex", args: f("-c", `sandbox_mode="workspace-write"`), want: writer},
		{name: "no sandbox setting", harness: "codex", want: writer},
		{name: "a builder's flags", harness: "codex", args: f("-s", "workspace-write", "-c", "sandbox_workspace_write.network_access=true", "--add-dir", "/w", "-a", "never"), want: writer},
		{name: "full access", harness: "codex", args: f("--sandbox", "danger-full-access"), want: writer},
		{name: "bypass", harness: "codex", args: f("--dangerously-bypass-approvals-and-sandbox"), want: writer},
		{name: "bypass after read-only", harness: "codex", args: f("-s", "read-only", "--dangerously-bypass-approvals-and-sandbox"), want: writer},
		{name: "the last -s wins, writer", harness: "codex", args: f("-s", "read-only", "-s", "workspace-write"), want: writer},
		{name: "the last -s wins, read-only", harness: "codex", args: f("-s", "workspace-write", "-s", "read-only"), want: ro},
		{name: "--profile", harness: "codex", args: f("--profile", "ro"), want: unknown},
		{name: "--profile=", harness: "codex", args: f("--profile=ro"), want: unknown},
		{name: "-p", harness: "codex", args: f("-p", "ro"), want: unknown},
		{name: "-c profile", harness: "codex", args: f("-c", "profile=ro"), want: unknown},
		{name: "a profile beside read-only", harness: "codex", args: f("-s", "read-only", "-p", "ro"), want: unknown},
		{name: "read-only only after --", harness: "codex", args: f("--", "-s", "read-only"), want: writer},
		{name: "dock flag alone", harness: "codex", dock: f("-s", "read-only"), want: ro},
		{name: "caller after dock", harness: "codex", dock: f("-s", "workspace-write"), args: f("-s", "read-only"), want: ro},
		{name: "caller writer after dock", harness: "codex", dock: f("-s", "read-only"), args: f("-s", "workspace-write"), want: writer},
		{name: "config.toml read-only", harness: "codex", config: `sandbox_mode = "read-only"`, want: ro},
		{name: "a flag after config.toml", harness: "codex", config: `sandbox_mode = "read-only"`, args: f("-s", "workspace-write"), want: writer},
		{name: "a read-only flag after config.toml", harness: "codex", config: `sandbox_mode = "workspace-write"`, args: f("-s", "read-only"), want: ro},
		{name: "-s beats a later -c", harness: "codex", args: f("-c", `sandbox_mode="read-only"`, "-s", "workspace-write"), want: writer},
		{name: "-s beats an earlier -c", harness: "codex", args: f("-s", "read-only", "-c", `sandbox_mode="workspace-write"`), want: ro},
		{name: "attached -s", harness: "codex", args: f("-sread-only"), want: ro},
		{name: "--approve-for-me", harness: "codex", config: `sandbox_mode = "read-only"`, args: f("--approve-for-me"), want: writer},
		{name: "config.toml profile", harness: "codex", config: `profile = "ro"`, want: unknown},
		{name: "unreadable config.toml", harness: "codex", config: "not = = toml", want: unknown},

		{name: "no write tool and write denied", harness: "copilot", args: f("--available-tools", "bash", "view", "grep", "glob", "--deny-tool=write"), want: tools},
		{name: "--deny-tool spaced", harness: "copilot", args: f("--available-tools", "bash", "view", "--deny-tool", "write"), want: tools},
		{name: "--deny-tool several values", harness: "copilot", args: f("--available-tools", "bash", "view", "--deny-tool", "shell(git push:*)", "write"), want: tools},
		{name: "--available-tools=", harness: "copilot", args: f("--available-tools=bash,view", "--deny-tool=write"), want: tools},
		{name: "allow-all changes nothing", harness: "copilot", args: f("--allow-all-tools", "--yolo", "--available-tools", "view", "--deny-tool=write"), want: tools},
		{name: "write not denied", harness: "copilot", args: f("--available-tools", "bash", "view", "grep", "glob"), want: writer},
		{name: "write denied but every tool available", harness: "copilot", args: f("--deny-tool=write"), want: writer},
		{name: "write tool available", harness: "copilot", args: f("--available-tools", "view", "write", "--deny-tool=write"), want: writer},
		{name: "edit tool available", harness: "copilot", args: f("--available-tools", "view", "edit", "--deny-tool=write"), want: writer},
		{name: "create tool available", harness: "copilot", args: f("--available-tools=view,create", "--deny-tool=write"), want: writer},
		{name: "Commodore's writer boat", harness: "copilot", args: f("--no-ask-user", "--allow-all-tools", "--available-tools", "bash", "view", "edit", "create", "glob", "grep", "--deny-tool", "shell(git push:*)"), want: writer},
		{name: "no flags", harness: "copilot", want: writer},
		{name: "tools on the dock, deny from the caller", harness: "copilot", dock: f("--available-tools", "view"), args: f("--deny-tool=write"), want: tools},
		{name: "deny only after --", harness: "copilot", args: f("--available-tools", "view", "--", "--deny-tool=write"), want: writer},

		{name: "Edit", harness: "claude", args: f("--disallowedTools", "Edit"), want: tools},
		{name: "Edit under a path", harness: "claude", args: f("--disallowedTools", "Edit(/w/**)"), want: writer},
		{name: "Commodore's shape", harness: "claude", args: f("--disallowedTools", "Edit(//Users/me/w/**)", "NotebookEdit(//Users/me/w/**)"), want: tools},
		{name: "Edit as a later value", harness: "claude", args: f("--disallowedTools", "NotebookEdit", "Edit"), want: tools},
		{name: "kebab spelling", harness: "claude", args: f("--disallowed-tools", "Edit"), want: tools},
		{name: "= form", harness: "claude", args: f("--disallowedTools=Edit"), want: tools},
		{name: "comma list", harness: "claude", args: f("--disallowedTools", "Bash(git *),Edit"), want: tools},
		{name: "space list", harness: "claude", args: f("--disallowedTools", "Bash(git *) Edit"), want: tools},
		{name: "NotebookEdit alone", harness: "claude", args: f("--disallowedTools", "NotebookEdit"), want: writer},
		{name: "Edit inside another rule", harness: "claude", args: f("--disallowedTools", "Bash(echo Edit)"), want: writer},
		{name: "values end at the next flag", harness: "claude", args: f("--disallowedTools", "NotebookEdit", "--allowedTools", "Edit"), want: writer},
		{name: "a builder's flags", harness: "claude", args: f("--model", "sonnet", "--permission-mode", "auto"), want: writer},
		{name: "no flags", harness: "claude", want: writer},
		{name: "--settings", harness: "claude", args: f("--settings", "/x.json"), want: unknown},
		{name: "--settings= on the dock", harness: "claude", dock: f(`--settings={}`), args: f("--disallowedTools", "Edit"), want: unknown},
		{name: "Edit on the dock alone", harness: "claude", dock: f("--disallowedTools", "Edit"), want: tools},
		{name: "Edit only after --", harness: "claude", args: f("--", "--disallowedTools", "Edit"), want: writer},
		{name: "the dock's list stops at the caller's args", harness: "claude", dock: f("--disallowedTools", "NotebookEdit"), args: f("Edit"), want: writer},
		{name: "a repeated list, only the last", harness: "claude", args: f("--disallowedTools", "Edit", "--disallowed-tools=Bash"), want: writer},
		{name: "a repeated list, Edit last", harness: "claude", dock: f("--disallowedTools", "Bash"), args: f("--disallowedTools", "Edit", "Write"), want: tools},
		{name: "copilot's tool list stops at the caller's args", harness: "copilot", dock: f("--deny-tool=write", "--available-tools", "view"), args: f("edit"), want: tools},
		{name: "copilot's deny list stops at the caller's args", harness: "copilot", dock: f("--available-tools=view", "--deny-tool", "shell"), args: f("write"), want: writer},

		{name: "Edit on the boat's folder", harness: "claude", args: deny("//Users/me/w/**"), want: tools},
		{name: "Edit above the folder", harness: "claude", args: deny("//Users/me/**"), want: tools},
		{name: "Edit on the filesystem root", harness: "claude", args: deny("//**"), want: tools},
		{name: "Edit on a subfolder", harness: "claude", args: deny("//Users/me/w/secrets/**"), want: writer},
		{name: "Edit under the project root", harness: "claude", args: deny("/repo/secrets/**"), want: writer},
		{name: "Edit elsewhere", harness: "claude", args: deny("//other/place/**"), want: writer},
		{name: "Edit on a folder sharing a prefix", harness: "claude", args: deny("//Users/me/wx/**"), want: writer},
		{name: "Edit **", harness: "claude", args: deny("**"), want: tools},
		{name: "Edit ./**", harness: "claude", args: deny("./**"), want: tools},
		{name: "Edit /**", harness: "claude", args: deny("/**"), want: tools},
		{name: "Edit ~/** above the folder", harness: "claude", args: deny("~/**"), want: tools},
		{name: "Edit ~/w/**", harness: "claude", args: deny("~/w/**"), want: tools},
		{name: "~ follows the dock's HOME", harness: "claude", args: deny("~/w/**"), dockHome: "/other", want: writer},
		{name: "~ with a relative HOME", harness: "claude", args: deny("~/**"), dockHome: "rel", want: writer},
		{name: "another user's ~", harness: "claude", args: deny("~me/**"), want: writer},
		{name: "a glob of files", harness: "claude", args: deny("*.md"), want: writer},
		{name: "a single star", harness: "claude", args: deny("*"), want: writer},
		{name: "files at any depth", harness: "claude", args: deny("**/*.go"), want: writer},
		{name: "a glob above the folder", harness: "claude", args: deny("//Users/*/**"), want: writer},
		{name: "a .. that leaves the folder", harness: "claude", args: deny("//Users/me/w/../other/**"), want: writer},
		{name: "a leading ..", harness: "claude", args: deny("../**"), want: writer},
		{name: "a . inside the path", harness: "claude", args: deny("//Users/me/./w/**"), want: writer},
		{name: "a doubled slash inside the path", harness: "claude", args: deny("//Users//me/**"), want: writer},
		{name: "the folder without /**", harness: "claude", args: deny("//Users/me/w"), want: writer},
		{name: "a trailing slash", harness: "claude", args: deny("//Users/me/w/**/"), want: writer},
		{name: "a narrow rule beside a covering one", harness: "claude", args: deny("//other/**", "//Users/me/w/**"), want: tools},
		{name: "a carve-out from a relative rule", harness: "claude", args: deny("**", "!src/**"), want: writer},
		{name: "a carve-out beside a bare Edit", harness: "claude", args: f("--disallowedTools", "Edit", "Edit(!src/**)"), want: tools},

		{name: "a harness Admiral has no rule for", harness: "opencode", args: f("-s", "read-only"), want: unknown},
	} {
		t.Run(c.harness+" "+c.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			ctx := ArgsContext{Home: "/Users/me", AdmiralHome: filepath.Join(home, ".admiral"), GOOS: "darwin", DockEnv: map[string]string{"CODEX_HOME": home}}
			if c.dockHome != "" {
				ctx.DockEnv["HOME"] = c.dockHome
			}
			if c.config != "" {
				if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(c.config+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := CrewAccess(ctx, c.harness, folder, c.dock, c.args); got != c.want {
				t.Errorf("CrewAccess(%s, dock %q, args %q) = %q, want %q", c.harness, c.dock, c.args, got, c.want)
			}
			dock, args := RedactLaunchArgs(c.harness, c.dock), RedactLaunchArgs(c.harness, c.args)
			if got := CrewAccess(ctx, c.harness, folder, dock, args); got != c.want {
				t.Errorf("redacted to dock %q, args %q: %q, want %q", dock, args, got, c.want)
			}
		})
	}
}

// Claude Code matches a Windows path as /c/Users/me, so that is how a rule has to name it.
func TestCrewAccessReadsClaudesRulesOnWindowsPaths(t *testing.T) {
	t.Parallel()
	const folder = `C:\Users\me\w`
	for pattern, want := range map[string]string{
		"//c/Users/me/w/**":         "readonly-tools",
		"//c/Users/me/**":           "readonly-tools",
		"//c/**":                    "readonly-tools",
		"//**":                      "readonly-tools",
		"~/w/**":                    "readonly-tools",
		"~/**":                      "readonly-tools",
		"**":                        "readonly-tools",
		"./**":                      "readonly-tools",
		"/**":                       "readonly-tools",
		"//d/**":                    "writer",
		"//c/Users/me/wx/**":        "writer",
		"//c/Users/me/w/secrets/**": "writer",
		"//Users/me/w/**":           "writer",
		"~/other/**":                "writer",
	} {
		ctx := ArgsContext{Home: `C:\Users\me`, AdmiralHome: `C:\Users\me\.admiral`, GOOS: "windows"}
		args := []string{"--disallowedTools", "Edit(" + pattern + ")"}
		if got := CrewAccess(ctx, "claude", folder, nil, args); got != want {
			t.Errorf("Edit(%s): access = %q, want %s", pattern, got, want)
		}
	}
}
