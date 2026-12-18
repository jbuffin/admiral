// A boat's recorded launch flags keep every flag name and only the values that decide access or the model.
package launcher

import (
	"slices"
	"strings"
	"testing"
)

func TestRedactLaunchArgsMasksValuesOutsideTheAllowlist(t *testing.T) {
	t.Parallel()
	const (
		secret = "fake-token-work-2"
		json   = `{"env":{"API_KEY":"fake-token-work-2"}}`
		m      = "\u2026"
	)
	f := func(a ...string) []string { return a }
	for _, c := range []struct {
		name, harness string
		args, want    []string
	}{
		{"claude allowlisted", "claude",
			f("--model", "opus", "--permission-mode=plan", "--disallowedTools", "Edit", "Write", "--allowed-tools=Bash(git *)", "--tools", "Read"),
			f("--model", "opus", "--permission-mode=plan", "--disallowedTools", "Edit", "Write", "--allowed-tools=Bash(git *)", "--tools", "Read")},
		{"claude others", "claude",
			f("--mcp-config", json, secret, "--settings="+json, "--append-system-prompt", secret, "--verbose"),
			f("--mcp-config", m, m, "--settings="+m, "--append-system-prompt", m, "--verbose")},
		{"claude one value only", "claude", f("--model", "opus", secret), f("--model", "opus", m)},
		{"codex allowlisted", "codex",
			f("-m", "gpt", "--model=gpt", "-mgpt", "-s", "read-only", "--sandbox=read-only", "-sread-only", "-a", "never", "-p", "ro", "--profile=ro"),
			f("-m", "gpt", "--model=gpt", "-mgpt", "-s", "read-only", "--sandbox=read-only", "-sread-only", "-a", "never", "-p", "ro", "--profile=ro")},
		{"codex settings", "codex",
			f("-c", `mcp_servers.x.env.API_KEY="`+secret+`"`, `-cmodel_providers.x.api_key=`+secret, "-c=a.b="+secret, "--config=a.b="+secret, "--config", secret,
				"-c", `sandbox_mode="read-only"`, "--config=profile=ro"),
			f("-c", "mcp_servers.x.env.API_KEY="+m, "-cmodel_providers.x.api_key="+m, "-c=a.b="+m, "--config=a.b="+m, "--config", m,
				"-c", `sandbox_mode="read-only"`, "--config=profile=ro")},
		{"copilot", "copilot",
			f("--model=gpt", "--available-tools", "view", "grep", "--deny-tool=write", "--allow-tool", "shell(ls)", "--additional-mcp-config", json, "--additional-mcp-config="+json),
			f("--model=gpt", "--available-tools", "view", "grep", "--deny-tool=write", "--allow-tool", "shell(ls)", "--additional-mcp-config", m, "--additional-mcp-config="+m)},
		{"an unknown harness", "other", f("--model", "x", "--k="+secret, "-H"+secret), f("--model", m, "--k="+m, "-H"+m)},
		{"after a bare --", "claude", f("--model", "opus", "--", "--model", secret), f("--model", "opus", "--", m, m)},
		{"a value shaped like a flag", "claude", f("--append-system-prompt", "- "+secret), f("--append-system-prompt", m)},
		{"none", "claude", nil, f()},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := RedactLaunchArgs(c.harness, c.args)
			if got == nil || !slices.Equal(got, c.want) {
				t.Errorf("redacted = %q, want %q", got, c.want)
			}
			if strings.Contains(strings.Join(got, " "), secret) {
				t.Errorf("redacted = %q still holds the secret", got)
			}
			if again := RedactLaunchArgs(c.harness, got); !slices.Equal(again, got) {
				t.Errorf("redacted twice = %q, want %q", again, got)
			}
		})
	}
}
