package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// The hook bundle is rewritten at every start and shared by all fleets.

// Except in Windows' exec forms, the binary is found through the ship's PATH ($ADMIRAL_HOME/bin).
func hookCommand(event string) string { return "admiral hook " + event }

// statusLine replaces the engineer's own (and its padding and refreshInterval); the wrapper
// keeps Claude's JSON and runs the engineer's line itself.
func statusLine(goos, home, flags string) map[string]any {
	program := "admiral"
	if goos == "windows" {
		// Claude Code takes only a command line here and gives it to Git Bash, which eats backslashes.
		path := strings.ReplaceAll(AdmiralBinary(goos, home), `\`, "/")
		program = "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
	return map[string]any{"type": "command", "command": program + " statusline" + flags}
}

// claudeHook runs Admiral with args. Windows takes it in exec form, by full path: a bare name is looked
// for in the ship's checkout first.
func claudeHook(goos, home string, args ...string) map[string]any {
	if goos == "windows" {
		return map[string]any{"type": "command", "command": AdmiralBinary(goos, home), "args": args}
	}
	return map[string]any{"type": "command", "command": "admiral " + strings.Join(args, " ")}
}

// PinShell keeps a Windows Claude in Git Bash, the one shell the guard reads.
func PinShell(goos string, settings map[string]any) map[string]any {
	if goos == "windows" {
		settings["env"] = map[string]any{"CLAUDE_CODE_USE_POWERSHELL_TOOL": "0"}
	}
	return settings
}

// MergeToolMatcher spells the case out: a matcher is a JavaScript regular expression,
// which has no (?i).
const MergeToolMatcher = "^mcp__.*([Mm][Ee][Rr][Gg][Ee]|[Ee][Nn][Qq][Uu][Ee][Uu][Ee])"

// ScoutEnv names the checkout of a scout, a ship that may read and look things up but changes nothing
// in it: the guard (`admiral guard pretooluse`) is in scout mode while it is non-empty, and refuses every
// call unless its value is a clean absolute path. The launcher sets it from the ship's own launch, so the
// ship cannot switch it off.
const ScoutEnv = "ADMIRAL_SCOUT"

// EventShipEnv marks a ship an outside event started, an accepted proposal's included, so its ship note leaves out how to message AdmiralBot; the server, not this, refuses its message.
const EventShipEnv = "ADMIRAL_EVENT_SHIP"

// ScoutEditMatcher is the harness's edit tools: a scout's guard refuses them inside its checkout.
const ScoutEditMatcher = "^(Edit|Write|MultiEdit|NotebookEdit)$"

// ScoutMCPMatcher matches the MCP tools whose name says they create or change a pull request, push, commit,
// merge, review, or write a file or branch, and every tool of a GitHub server whose name does not start with
// get_, list_ or search_. The guard decides with the same expression. It is both a JavaScript and an RE2
// expression, so it has no lookahead and no (?i): the read verbs are spelled as their complement and the case out.
var ScoutMCPMatcher = scoutMCPMatcher()

func scoutMCPMatcher() string {
	fold := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if u := strings.ToUpper(string(r)); u != string(r) {
				b.WriteString("[" + u + string(r) + "]")
			} else {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	words := []string{"pull_request", "push", "merge", "branch", "commit", "review"}
	for i, w := range words {
		words[i] = fold(w)
	}
	verbs := fold("(create|update|delete|write|edit|upload|remove|move)")
	kw := "(?:" + strings.Join(words, "|") + "|" + verbs + `\w*` + fold("file") + ")"
	notRead := notPrefixed([]string{"get_", "list_", "search_"})
	return "^mcp__(?:.*__(?:" + kw + "|" + notRead + ".*" + kw + ")|.*" + fold("github") + ".*__" + notRead + ")"
}

// notPrefixed matches a string that starts with none of prefixes, as a pattern with no lookahead.
func notPrefixed(prefixes []string) string {
	groups := map[byte][]string{}
	var order []byte
	for _, p := range prefixes {
		if _, ok := groups[p[0]]; !ok {
			order = append(order, p[0])
		}
		groups[p[0]] = append(groups[p[0]], p[1:])
	}
	alts := []string{"$", "[^" + string(order) + "]"}
	for _, c := range order {
		if slices.Contains(groups[c], "") {
			continue
		}
		alts = append(alts, string(c)+notPrefixed(groups[c]))
	}
	return "(?:" + strings.Join(alts, "|") + ")"
}

// Claude Code lets a call through when a PreToolUse hook times out or fails, so onFailure
// "block" (Claude Code 2.1.295 and later) turns both into a refusal.
func guardGroup(goos, home, matcher string) map[string]any {
	hook := claudeHook(goos, home, "guard", "pretooluse")
	hook["timeout"], hook["onFailure"] = 10, "block"
	return map[string]any{"matcher": matcher, "hooks": []any{hook}}
}

// Format: https://code.claude.com/docs/en/hooks. Matching hooks of one event run in
// parallel, so the working PreToolUse hook skips AskUserQuestion, whose hook says needs_you.
func claudeSettings(goos, home string) map[string]any {
	group := func(matcher, event string) map[string]any {
		g := map[string]any{"hooks": []any{claudeHook(goos, home, "hook", event)}}
		if matcher != "" {
			g["matcher"] = matcher
		}
		return g
	}
	guard := func(matcher string) map[string]any { return guardGroup(goos, home, matcher) }
	shell := "Bash|Monitor"
	if goos == "windows" {
		shell = "Bash|PowerShell|Monitor"
	}
	return PinShell(goos, map[string]any{"statusLine": statusLine(goos, home, ""), "hooks": map[string]any{
		"PermissionRequest": []any{group("", "PermissionRequest")},
		"PreToolUse": []any{
			group("AskUserQuestion", "PreToolUse"),
			group("^(?!AskUserQuestion$).*", "PreToolUse"),
			guard(shell),
			guard("^mcp__.*pull_request_review.*$"),
			guard(MergeToolMatcher),
			guard(ScoutEditMatcher),
			guard(ScoutMCPMatcher),
		},
		"Notification":       []any{group("permission_prompt", "Notification"), group("elicitation_dialog", "Notification")},
		"Stop":               []any{group("", "Stop")},
		"UserPromptSubmit":   []any{group("", "UserPromptSubmit")},
		"PostToolUse":        []any{group("", "PostToolUse")},
		"PostToolUseFailure": []any{group("", "PostToolUseFailure")},
		"SubagentStart":      []any{group("", "SubagentStart")},
		"SubagentStop":       []any{group("", "SubagentStop")},
		// Not admiral hook SessionStart: that would rebind the ship's transcript to a source other than launch.
		// ShipSessionStart clears the subagent list on a new session and notes the conversation the session is in.
		"SessionStart": []any{
			map[string]any{"hooks": []any{claudeHook(goos, home, "ship-note")}},
			map[string]any{"hooks": []any{claudeHook(goos, home, "hook", "ShipSessionStart")}},
		},
	}})
}

// ChatServer is the name of the one MCP server the chat gets; the allow rule below follows it.
const ChatServer = "admiral"

// FencePermissions is all the chat may do: it runs under --permission-mode dontAsk with no
// built-in tool, so only the named server's tools are allowed, and the edit tools stay denied
// as a backstop.
func FencePermissions(server string) map[string]any {
	return map[string]any{
		"allow":                               []any{"mcp__" + server + "__*"},
		"deny":                                []any{"Edit", "Write", "NotebookEdit"},
		"blockReadsOutsideWorkingDirectories": true,
	}
}

// FenceArgs are the flags that fence a Claude Code run to the one MCP server its config names:
// no built-in tool, no MCP server but that one, nothing the settings don't allow, and none of
// the engineer's own settings. The chat and the fence probe both run with exactly these.
func FenceArgs(settings, mcpConfig string) []string {
	return []string{"--permission-mode", "dontAsk", "--setting-sources", "project", "--tools", "",
		"--strict-mcp-config", "--mcp-config", mcpConfig, "--settings", settings}
}

// ChatAutoCompactWindow is the backstop, in tokens: Admiral's own resets fire long before it. A
// CLAUDE_CODE_AUTO_COMPACT_WINDOW in the environment or a per-model setting overrides it.
const ChatAutoCompactWindow = 300000

// No idle_prompt: it fires after a minute of quiet and would turn every idle chat into
// waiting. SessionStart has no matcher, since Claude Code would match it against the source.
func claudeChatSettings(goos, home string) map[string]any {
	group := func(matcher, event string) map[string]any {
		g := map[string]any{"hooks": []any{claudeHook(goos, home, "hook", event)}}
		if matcher != "" {
			g["matcher"] = matcher
		}
		return g
	}
	return PinShell(goos, map[string]any{"statusLine": statusLine(goos, home, " --chat"), "autoCompactWindow": ChatAutoCompactWindow, "permissions": FencePermissions(ChatServer), "hooks": map[string]any{
		"SessionStart":     []any{group("", "SessionStart")},
		"PreCompact":       []any{group("auto", "PreCompact")},
		"UserPromptSubmit": []any{group("", "UserPromptSubmit")},
		"PostToolUse":      []any{group("", "PostToolUse")},
		"Notification":     []any{group("permission_prompt", "Notification"), group("elicitation_dialog", "Notification")},
		"Stop":             []any{group("", "Stop")},
	}})
}

// Copilot 1.0.109 loads this plugin from --plugin-dir and runs these hooks, as its session-state events show.
func copilotHooks(goos, home string) any {
	entry := func(matcher, event string) map[string]any {
		e := map[string]any{"type": "command", "bash": hookCommand(event)}
		if goos == "windows" {
			e = map[string]any{"type": "command", "exec": AdmiralBinary(goos, home), "args": []string{"hook", event}}
		}
		if matcher != "" {
			e["matcher"] = matcher
		}
		return e
	}
	return map[string]any{"version": 1, "hooks": map[string]any{
		"sessionStart":        []any{entry("", "sessionStart")},
		"notification":        []any{entry("permission_prompt|elicitation_dialog", "notification")},
		"preToolUse":          []any{entry("ask_user", "preToolUse")},
		"agentStop":           []any{entry("", "agentStop")},
		"userPromptSubmitted": []any{entry("", "userPromptSubmitted")},
		"postToolUse":         []any{entry("", "postToolUse")},
		"subagentStart":       []any{entry("", "subagentStart")},
		"subagentStop":        []any{entry("", "subagentStop")},
	}}
}

// https://learn.chatgpt.com/docs/hooks does not say how -c maps onto hook tables; the
// inline form is the same value as the config.toml tables.
var codexEvents = []string{"SessionStart", "PermissionRequest", "Stop", "UserPromptSubmit", "PostToolUse", "Interrupt", "SubagentStart", "SubagentStop"}

func codexFlags() []string {
	var out []string
	for _, e := range codexEvents {
		out = append(out, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command="%s"}]}]`, e, hookCommand(e)))
	}
	return append(out, "-c", `tui.notification_method="bel"`)
}

const codexUpdateKey = "check_for_update_on_startup"

// Trust for this run only. The path sits in the value because Codex splits a -c key on every dot.
func codexTrustFlags(dir string) []string {
	return []string{"-c", "projects={" + strconv.Quote(dir) + `={trust_level="trusted"}}`}
}

func WriteBundle(dir string) error { return writeBundle(runtime.GOOS, dir) }

// writeBundle takes the OS whose launch settings it writes.
func writeBundle(goos, dir string) error {
	// A hook runs from the ship's checkout, so a path in one is absolute.
	home, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root := filepath.Join(dir, "harness")
	files := map[string]any{
		filepath.Join(root, "claude-settings.json"):      claudeSettings(goos, home),
		filepath.Join(root, "chat-claude-settings.json"): claudeChatSettings(goos, home),
		filepath.Join(root, "copilot", "plugin.json"): map[string]any{"name": "admiral",
			"description": "Tells Admiral when a ship needs you", "version": "1.0.0"},
		filepath.Join(root, "copilot", "hooks.json"): copilotHooks(goos, home),
	}
	for p, v := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(p, append(raw, '\n'), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func ClaudeSettingsPath(home string) string {
	return filepath.Join(home, "harness", "claude-settings.json")
}
func claudeChatSettingsPath(home string) string {
	return filepath.Join(home, "harness", "chat-claude-settings.json")
}
func copilotPluginDir(home string) string { return filepath.Join(home, "harness", "copilot") }
