package allowrules

import (
	"encoding/json"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/standing"
)

// Prompt is a logged prompt with what the log can't say about the launch it came in.
type Prompt struct {
	permlog.Record
	Restricted bool
	// Tier is the trigger tier of the event that launched the ship; zero for a launch the engineer made.
	Tier standing.Tier
}

// Candidate is a rule worth proposing to a fleet, with the prompts it came from.
type Candidate struct {
	Fleet   string
	Rule    Rule
	Prompts []permlog.Record
}

// Count is how many prompts the rule would have answered.
func (c Candidate) Count() int { return len(c.Prompts) }

// Refusal is a prompt, or one rule drawn from it, that will not be proposed, and why.
type Refusal struct {
	Prompt permlog.Record
	Rule   Rule // empty when the prompt gave no rule
	Reason string
}

// Candidates turns logged prompts into the allow rules worth proposing, in the order their first prompt came.
// fleets holds each fleet's rules and skips; home is Admiral's home, where a ship may write only its own report and inbox.
// Each prompt that yields no candidate comes back as a refusal with its reason, except a log line read again (same
// ship and ID), and a suggestion that is no allow rule when another suggestion of the same prompt gave one.
func Candidates(prompts []Prompt, fleets map[string]Fleet, home string) ([]Candidate, []Refusal) {
	var out []Candidate
	var refused []Refusal
	seen := map[[2]string]bool{}
	for _, p := range prompts {
		rec := p.Record
		key := [2]string{rec.Ship, rec.ID}
		if seen[key] {
			continue
		}
		seen[key] = true
		if why := untrusted(p); why != "" {
			refused = append(refused, Refusal{Prompt: rec, Reason: why})
			continue
		}
		rules, why := rulesFor(rec, place{home: home, ship: rec.Ship})
		if why != "" {
			refused = append(refused, Refusal{Prompt: rec, Reason: why})
			continue
		}
		for _, r := range rules {
			if why := r.reason; why != "" {
				refused = append(refused, Refusal{Prompt: rec, Rule: r.Rule, Reason: why})
				continue
			}
			if err := r.Check(); err != nil {
				refused = append(refused, Refusal{Prompt: rec, Rule: r.Rule, Reason: err.Error()})
				continue
			}
			fl := fleets[rec.Fleet]
			switch {
			case slices.ContainsFunc(fl.Rules, r.Same):
				refused = append(refused, Refusal{Prompt: rec, Rule: r.Rule, Reason: "already allowed"})
				continue
			case slices.ContainsFunc(fl.Skipped, r.Same):
				refused = append(refused, Refusal{Prompt: rec, Rule: r.Rule, Reason: "the engineer skipped it"})
				continue
			}
			i := slices.IndexFunc(out, func(c Candidate) bool { return c.Fleet == rec.Fleet && c.Rule.Same(r.Rule) })
			if i < 0 {
				out = append(out, Candidate{Fleet: rec.Fleet, Rule: r.Rule})
				i = len(out) - 1
			}
			// One prompt can draw the same rule twice, as Copilot's identifiers can repeat.
			if !slices.ContainsFunc(out[i].Prompts, func(q permlog.Record) bool { return q.Ship == rec.Ship && q.ID == rec.ID }) {
				out[i].Prompts = append(out[i].Prompts, rec)
			}
		}
	}
	return out, refused
}

func untrusted(p Prompt) string {
	switch {
	case p.By == permlog.Timeout:
		return "the reviewer timed out"
	case p.Answer == permlog.Deny:
		return "it was denied"
	case p.Answer != permlog.Allow:
		return "it was never allowed"
	case p.By != permlog.Person:
		return "a person did not allow it by hand"
	case p.Restricted:
		return "it came from a restricted ship"
	case p.Tier >= standing.T2:
		return "its ship was launched by a T2 or T3 event"
	case p.Fleet == "":
		return "the log names no fleet"
	}
	return ""
}

// drawn is one rule drawn from a prompt, or why the never list refuses it.
type drawn struct {
	Rule
	reason string
}

// rulesFor is the narrowest rules the prompt's harness itself offers for it, or why it offers none.
func rulesFor(rec permlog.Record, at place) ([]drawn, string) {
	switch rec.Harness {
	case "claude":
		if rec.Repo == "" {
			return nil, "the log names no repo"
		}
		return claudeRules(rec, at)
	case "copilot":
		if rec.Repo == "" {
			return nil, "the log names no repo"
		}
		return copilotRules(rec, at)
	case "codex":
		return codexRule(rec, at)
	}
	return nil, "no allow rules for harness " + rec.Harness
}

func claudeRules(rec permlog.Record, at place) ([]drawn, string) {
	var sugs []struct {
		Type     string `json:"type"`
		Behavior string `json:"behavior"`
		Rules    []struct {
			Tool    string `json:"toolName"`
			Content string `json:"ruleContent"`
		} `json:"rules"`
	}
	if len(rec.Call.Suggestions) == 0 || json.Unmarshal(rec.Call.Suggestions, &sugs) != nil {
		return nil, "Claude Code offered no rule"
	}
	var out []drawn
	for _, s := range sugs {
		if s.Type != "addRules" || s.Behavior != "allow" {
			continue
		}
		for _, r := range s.Rules {
			text := r.Tool
			if r.Content != "" {
				text += "(" + r.Content + ")"
			}
			out = append(out, drawn{
				Rule:   Rule{Harness: "claude", Repo: rec.Repo, Rule: text},
				reason: refuseClaude(r.Tool, r.Content, at),
			})
		}
	}
	if len(out) == 0 {
		return nil, "Claude Code offered no rule"
	}
	return out, ""
}

func refuseClaude(tool, content string, at place) string {
	switch {
	case tool == "WebFetch" || tool == "WebSearch":
		return refusal(NeverNetwork, tool)
	case strings.HasPrefix(tool, "mcp__"):
		return "an MCP tool's effects can't be checked against the never list"
	case content == "":
		return "it would allow every " + tool + " call"
	case tool == "Bash":
		r, ok := claudeShell(content)
		if !ok {
			return "Admiral can't read the rule's command: " + content
		}
		return refuseShell(r, at)
	case tool == "Read" || tool == "Edit" || tool == "Write" || tool == "MultiEdit" || tool == "NotebookEdit":
		// Claude Code reads //path as absolute, /path as relative to the settings file, and a bare path as relative.
		switch {
		case colonDrive.MatchString(content):
			// The never list speaks first, so a marked path keeps its group.
			if why := refusePathWord(content[1:], at); why != "" {
				return why
			}
			return "Claude Code never matches a drive written with a colon: write it as //" + strings.ToLower(content[2:3]) + "/"
		case strings.HasPrefix(content, "//"):
			return refusePath("", drivePath(content[1:]), at)
		case strings.HasPrefix(content, "/"):
			return refusal(NeverOutside, content)
		case len(filepath.VolumeName(content)) == 2:
			// C:\x and C:/x on Windows. A UNC path stays relative, so judging it opens no share.
			return refusePath("", content, at)
		}
		return refusePath(content, "", at)
	}
	return "no narrow rule form for " + tool
}

var colonDrive = regexp.MustCompile(`^//[A-Za-z]:`)

// claudeShell reads a Bash rule's content: "cmd:*" and "cmd *" allow every command that starts with cmd.
func claudeShell(content string) (shellRule, bool) {
	prefix := false
	for _, suffix := range []string{":*", " *"} {
		if s, ok := strings.CutSuffix(content, suffix); ok {
			content, prefix = s, true
			break
		}
	}
	if strings.ContainsAny(content, "*?[") {
		return shellRule{}, false
	}
	words, ok := splitWords(content)
	return shellRule{words: words, prefix: prefix}, ok
}

func copilotRules(rec permlog.Record, at place) ([]drawn, string) {
	c := rec.Call
	switch c.Kind {
	case "shell":
		if len(c.Identifiers) == 0 {
			return nil, "Copilot offered no command identifier"
		}
		var out []drawn
		for _, id := range c.Identifiers {
			out = append(out, drawn{Rule: Rule{Harness: "copilot", Repo: rec.Repo, Rule: "shell(" + id + ")"}, reason: refuseIdentifier(id, at)})
		}
		return out, ""
	case "write":
		if c.PromptKind == "path" {
			return nil, "Copilot asks for the folder first, and no write rule answers that"
		}
		// A relative write(name) would match that name in every directory. The never list speaks first.
		if len(c.Paths) != 1 || !filepath.IsAbs(c.Paths[0]) && (!path.IsAbs(c.Paths[0]) || refusePathWord(c.Paths[0], at) == "") {
			return nil, "Copilot named no single absolute file"
		}
		p := c.Paths[0]
		reason := refusePath("", p, at)
		if c.Cwd != "" && !strings.Contains(p, "..") && strings.HasPrefix(reason, "on the never list ("+NeverOutside+")") {
			if inside, err := pathid.Inside(p, c.Cwd); err == nil && inside {
				reason = "a write rule names one absolute file, which no other checkout of the repo shares"
			}
		}
		return []drawn{{Rule: Rule{Harness: "copilot", Repo: rec.Repo, Rule: "write(" + p + ")"}, reason: reason}}, ""
	case "url":
		return nil, refusal(NeverNetwork, strings.Join(c.URLs, " "))
	case "mcp":
		return nil, "an MCP tool's effects can't be checked against the never list"
	}
	return nil, "no narrow rule form for a Copilot " + c.Kind + " request"
}

// refuseIdentifier is the never list's reason to refuse Copilot's shell(id), which allows every command under id,
// so id is judged as a prefix.
func refuseIdentifier(id string, at place) string {
	words, ok := splitWords(id)
	if !ok || strings.ContainsAny(id, ":*()") {
		return "Admiral can't read the identifier: " + id
	}
	return refuseShell(shellRule{words: words, prefix: true}, at)
}

var plainWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var longFlag = regexp.MustCompile(`^--[a-z][a-z0-9-]*$`)
var programWord = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]*$`)

// firstWord is a command's first word, quoted or bare, read without judging what follows it.
func firstWord(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		if word, _, found := strings.Cut(s[1:], s[:1]); found {
			return word
		}
	}
	word, _, _ := strings.Cut(s, " ")
	return word
}

// codexRule is the command's argv as a prefix rule, up to its first argument that isn't a plain word or a long option
// without a value: a short option, an option with =value, a path or a number ends it.
func codexRule(rec permlog.Record, at place) ([]drawn, string) {
	if rec.Call.Kind != "shell" {
		return nil, "Codex rules cover commands only"
	}
	// PowerShell ends a string at a curly quote too, so a command could hide behind one from splitWords.
	if runtime.GOOS == "windows" && strings.ContainsAny(rec.Call.Command, "‘’‚‛“”„") {
		return nil, "it holds a curly quote, which PowerShell reads as a quote"
	}
	words, ok := splitWords(rec.Call.Command)
	if ok && len(words) == 3 && slices.Contains([]string{"bash", "sh", "zsh"}, path.Base(words[0])) &&
		(words[1] == "-c" || words[1] == "-lc") {
		words, ok = splitWords(words[2])
	}
	if !ok {
		// A PowerShell wrapper's quoting is no bash, so only its program can be read.
		if name := programName(firstWord(rec.Call.Command)); name == "pwsh" || name == "powershell" {
			return nil, refusal(NeverInterpreter, name)
		}
		return nil, "it runs more than one plain command"
	}
	if !programWord.MatchString(words[0]) {
		return nil, "the command names its program by path: " + words[0]
	}
	n := 1
	for n < len(words) && (plainWord.MatchString(words[n]) || longFlag.MatchString(words[n])) {
		n++
	}
	pattern := slices.Clone(words[:n])
	reason := refuseShell(shellRule{words: pattern, prefix: true}, at)
	if reason == "" && writesOutput(words) {
		reason = refusal(NeverOutside, "--output")
	}
	return []drawn{{Rule: Rule{Harness: "codex", Pattern: pattern}, reason: reason}}, ""
}
