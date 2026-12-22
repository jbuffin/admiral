package allowrules

// Which Copilot prompts an allow rule may answer on a running ship.

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"testing"
)

type copilotPrompt struct {
	rules              []string
	permission, prompt map[string]any
	policy             map[string]any // the event's approvalPolicy; nil sends none
}

// shellPrompt is the pair of requests Copilot sends for a command with these identifiers, under these rules.
func shellPrompt(rules []string, identifiers ...string) *copilotPrompt {
	commands, segments := []map[string]any{}, []map[string]any{}
	for _, id := range identifiers {
		commands = append(commands, map[string]any{"identifier": id, "readOnly": false})
		segments = append(segments, segment(id, id))
	}
	return &copilotPrompt{
		rules: rules,
		permission: map[string]any{"kind": "shell", "toolCallId": "t", "commands": commands, "commandSegments": segments, "hasParseErrors": false,
			"hasWriteFileRedirection": false, "possibleUrls": []any{}},
		prompt: map[string]any{"kind": "commands", "commandIdentifiers": identifiers, "toolCallId": "t"},
	}
}

// segment is one command of a shell prompt, as the server splits it.
func segment(identifier, text string) map[string]any {
	return map[string]any{"identifier": identifier, "fullCommandText": text, "hasUnboundExecutableContent": false}
}

func writePrompt(rule, fileName string) *copilotPrompt {
	return &copilotPrompt{
		rules:      []string{rule},
		permission: map[string]any{"kind": "write", "toolCallId": "t", "fileName": fileName},
		prompt:     map[string]any{"kind": "write", "fileName": fileName, "toolCallId": "t"},
	}
}

func (p *copilotPrompt) match(t *testing.T) (string, bool) {
	t.Helper()
	raw := func(v map[string]any) json.RawMessage {
		if v == nil {
			return nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	rules := make([]Rule, len(p.rules))
	for i, r := range p.rules {
		rules[i] = Rule{Harness: "copilot", Repo: "acme/widgets", Rule: r}
	}
	return Match(rules, raw(p.permission), raw(p.prompt), raw(p.policy), home, "alpha")
}

func TestARuleMatchesEveryCommandIdentifierByItsExactName(t *testing.T) {
	// the shell request in the shape captured from a running Copilot
	captured := shellPrompt([]string{"shell(make)"}, "make")
	captured.permission = map[string]any{}
	if err := json.Unmarshal([]byte(`{"kind":"shell","toolCallId":"t","fullCommandText":"make u3-final","shellType":"bash",
		"commands":[{"identifier":"make","readOnly":false,"allowMatchIdentifier":null}],"hasParseErrors":false,
		"commandSegments":[{"identifier":"make","fullCommandText":"make u3-final","allowMatchIdentifier":null,
		"staticTokens":["make","u3-final"],"hasUnboundExecutableContent":false,"workingDirectory":"/tmp/work"}],
		"possiblePaths":["u3-final"],"hasWriteFileRedirection":false,"possibleUrls":[]}`), &captured.permission); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		p    *copilotPrompt
		want string // empty when more than one rule covers the prompt, so none is the one
	}{
		{"a captured request", captured, "shell(make)"},
		{"one command", shellPrompt([]string{"shell(make)"}, "make"), "shell(make)"},
		{"a subcommand identifier", shellPrompt([]string{"shell(go test)"}, "go test"), "shell(go test)"},
		{"each command under its own rule", shellPrompt([]string{"shell(make)", "shell(go test)"}, "go test", "make"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rule, ok := c.p.match(t)
			if !ok || (c.want != "" && rule != c.want) {
				t.Errorf("Match = %q, %v, want a match naming %q", rule, ok, c.want)
			}
		})
	}
}

// Each case first matches as it stands, then must not after its one change.
func TestAPromptNoRuleCoversIsLeftToThePerson(t *testing.T) {
	makeCase := func() *copilotPrompt { return shellPrompt([]string{"shell(make)"}, "make") }
	identifiers := func(ids ...string) func(*copilotPrompt) {
		return func(p *copilotPrompt) {
			q := shellPrompt(p.rules, ids...)
			p.permission, p.prompt = q.permission, q.prompt
		}
	}
	permission := func(field string, v any) func(*copilotPrompt) {
		return func(p *copilotPrompt) { p.permission[field] = v }
	}
	cases := []struct {
		name   string
		change func(*copilotPrompt)
	}{
		{"the identifier only starts with the rule's words", identifiers("make check")},
		{"the identifier only starts with the rule's letters", identifiers("makefoo")},
		{"one identifier of two has no rule", identifiers("make", "go test")},
		{"no identifier", identifiers()},
		{"no command segments", permission("commandSegments", nil)},
		{"an empty list of segments", permission("commandSegments", []any{})},
		{"a segment with unbound executable content", permission("commandSegments",
			[]any{segment("make", "make"), map[string]any{"identifier": "make", "fullCommandText": "make", "hasUnboundExecutableContent": true}})},
		{"a segment that doesn't say whether it has unbound content", permission("commandSegments",
			[]any{map[string]any{"identifier": "make", "fullCommandText": "make"}})},
		{"a redirection into a file", permission("hasWriteFileRedirection", true)},
		{"the command did not parse", permission("hasParseErrors", true)},
		{"the command names a URL", permission("possibleUrls", []any{map[string]any{"url": "https://example.com"}})},
		{"the prompt asks about a path", func(p *copilotPrompt) { p.prompt["kind"] = "path" }},
		{"a recovered prompt has no permission request", func(p *copilotPrompt) { p.permission = nil }},
		{"a read request", permission("kind", "read")},
		{"a url request", permission("kind", "url")},
		{"an mcp request", permission("kind", "mcp")},
		{"the rule is a prefix rule", func(p *copilotPrompt) { p.rules = []string{"shell(make:*)"} }},
		{"the rule is a write rule", func(p *copilotPrompt) { p.rules = []string{"write(make)"} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := makeCase()
			if _, ok := p.match(t); !ok {
				t.Fatal("the unchanged prompt did not match")
			}
			c.change(p)
			if rule, ok := p.match(t); ok {
				t.Errorf("Match = %q, want no match", rule)
			}
		})
	}
}

// A rule edited into the store by hand has passed no never-list check, so the match makes its own.
func TestANeverListedRuleAnswersNothing(t *testing.T) {
	for _, id := range []string{"git push", "gh pr", "gh pr merge", "rm", "cat", "python3", "make (x)", "make; rm -rf /"} {
		t.Run(id, func(t *testing.T) {
			p := shellPrompt([]string{"shell(make)", "shell(" + id + ")"}, "make")
			if _, ok := p.match(t); !ok {
				t.Fatal("the prompt did not match beside the never-listed rule")
			}
			q := shellPrompt(p.rules, id)
			if rule, ok := q.match(t); ok {
				t.Errorf("Match = %q, want no match", rule)
			}
		})
	}
}

func TestAWriteRuleMatchesOnlyItsOwnFileInTheShipsReportAndInbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Copilot write rules aren't read with Windows paths yet")
	}
	own := home + "/reports/alpha.json"
	rule := "write(" + own + ")"
	if got, ok := writePrompt(rule, own).match(t); !ok || got != rule {
		t.Fatalf("Match = %q, %v, want %q", got, ok, rule)
	}
	dotted := home + "/reports/../reports/alpha.json"
	cases := map[string]*copilotPrompt{
		"another file":            writePrompt(rule, home+"/reports/alpha.txt"),
		"a path that climbs":      writePrompt("write("+dotted+")", dotted),
		"a file outside":          writePrompt("write(/etc/hosts)", "/etc/hosts"),
		"another ship's report":   writePrompt("write("+home+"/reports/beta.json)", home+"/reports/beta.json"),
		"a shell rule, not write": writePrompt("shell("+own+")", own),
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if got, ok := p.match(t); ok {
				t.Errorf("Match = %q, want no match", got)
			}
		})
	}
}

func TestAPromptThatNeedsAPersonIsNotAnsweredByAnyRule(t *testing.T) {
	prompts := map[string]func() *copilotPrompt{
		"shell": func() *copilotPrompt { return shellPrompt([]string{"shell(make)"}, "make") },
		"write": func() *copilotPrompt {
			file := filepath.Join(home, "inbox", "alpha", "note.md")
			return writePrompt("write("+file+")", file)
		},
	}
	grant := map[string]any{"path": "/etc", "access": "readwrite"}
	changes := map[string]func(*copilotPrompt){
		"the host may not auto-approve": func(p *copilotPrompt) { p.policy = map[string]any{"hostAutoApprovalAllowed": false} },
	}
	for field, v := range map[string]any{"requestSandboxBypass": true, "requestSandboxPermissive": true,
		"managedApprovalRequired": true, "sandboxPathGrant": grant} {
		changes[field+" on the permission request"] = func(p *copilotPrompt) { p.permission[field] = v }
		changes[field+" on the prompt request"] = func(p *copilotPrompt) { p.prompt[field] = v }
	}
	for kind, prompt := range prompts {
		for name, change := range changes {
			t.Run(kind+", "+name, func(t *testing.T) {
				if kind == "write" && runtime.GOOS == "windows" {
					t.Skip("Copilot write rules aren't read with Windows paths yet")
				}
				p := prompt()
				p.policy = map[string]any{"hostAutoApprovalAllowed": true}
				p.permission["requestSandboxBypass"], p.prompt["sandboxPathGrant"] = false, nil
				if _, ok := p.match(t); !ok {
					t.Fatal("the unchanged prompt did not match")
				}
				change(p)
				if rule, ok := p.match(t); ok {
					t.Errorf("Match = %q, want no match", rule)
				}
			})
		}
	}
}

// A rule names a command's identifier, so the never list's arguments are judged on the text it runs as.
func TestACommandIsAlsoJudgedAsItWouldRun(t *testing.T) {
	cases := []struct {
		identifier, text string
		answered         bool
	}{
		{"git log", "git log --oneline -5", true},
		{"go test", `go test -run '^TestA$' ./...`, true},
		{"make", "make -j4 check", true},
		{"git log", "git log -1 --output=out.txt", false},
		{"git log", "git log --output out.txt", false},
		{"git log", "git -C dir log --output=out.txt", false},
		{"git log", "git -c core.pager=touch log", false},
		{"git log", "/usr/bin/GIT log --output=out.txt", false},
		{"make", `make --eval='x:;touch y'`, false},
		{"make", "X=1 make", false},
		{"make", "make $(cat targets)", false},
		{"make", "", false},
		{"git log", "/usr/bin/GIT log -5", false},
		{"git log", "./git log -5", false},
		{"git log", "env git log --output=out.txt", false},
		{"git log", "timeout 5 git log --output=out.txt", false},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			p := shellPrompt([]string{"shell(" + c.identifier + ")"}, c.identifier)
			p.permission["commandSegments"] = []any{segment(c.identifier, c.text)}
			if rule, ok := p.match(t); ok != c.answered {
				t.Errorf("Match = %q, %v, want %v", rule, ok, c.answered)
			}
		})
	}
}

func TestEveryCommandOfAPromptNeedsItsTextRead(t *testing.T) {
	p := shellPrompt([]string{"shell(make)", "shell(go test)"}, "make", "go test")
	for _, segments := range [][]any{
		{segment("make", "make")},
		{segment("make", "make"), segment("go test", "go test"), segment("go vet", "go vet")},
	} {
		p.permission["commandSegments"] = segments
		if rule, ok := p.match(t); ok {
			t.Errorf("Match with segments %v = %q, want no match", segments, rule)
		}
	}
}
