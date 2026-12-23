package allowrules

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/pathid"
)

// The never list's groups, as a refusal names them.
const (
	NeverPushMerge   = "pushes and merges"
	NeverGHAPI       = "gh api writes"
	NeverPublish     = "publishes"
	NeverInterpreter = "interpreters and commands that run arbitrary text"
	NeverDelete      = "deletes and history rewrites"
	NeverNetwork     = "network fetches and new URLs"
	NeverSecret      = "secrets and identity"
	NeverOutside     = "writes outside the worktree"
	NeverWiring      = "changes to permissions or Admiral's wiring"
)

// never is one command the never list refuses: every command that starts with prefix, or, when args is set, only
// those that also carry one of args. A rule that could run such a command is refused.
type never struct {
	group  string
	prefix []string
	args   []string
}

func nv(group string, cmds ...string) []never {
	out := make([]never, len(cmds))
	for i, c := range cmds {
		out[i] = never{group: group, prefix: strings.Fields(c)}
	}
	return out
}

var neverList = slices.Concat(
	nv(NeverPushMerge, "git push", "git subtree push", "git lfs push", "git send-pack", "git merge", "git pull", "gh pr merge", "gh repo sync", "gh merge"),
	nv(NeverGHAPI, "gh api", "gh pr close", "gh pr lock", "gh issue close", "gh issue delete", "gh issue lock",
		"gh issue transfer", "gh repo delete", "gh repo edit", "gh repo rename", "gh repo archive",
		"gh repo unarchive", "gh repo deploy-key", "gh secret", "gh variable", "gh ruleset", "gh workflow run",
		"gh workflow enable", "gh workflow disable", "gh run cancel", "gh run delete", "gh cache delete",
		"gh label delete", "gh project delete", "gh project close", "gh gist"),
	nv(NeverPublish, "npm publish", "npm unpublish", "npm deprecate", "npm dist-tag", "yarn publish", "yarn npm publish",
		"pnpm publish", "bun publish", "cargo publish", "cargo yank", "gem push", "twine", "poetry publish",
		"uv publish", "docker push", "podman push", "gh release", "goreleaser", "vsce", "ovsx", "pod trunk", "flit publish",
		"hatch publish", "dotnet nuget push", "nuget push", "mvn deploy", "gradle publish"),
	nv(NeverInterpreter, "bash", "sh", "zsh", "fish", "dash", "ksh", "csh", "tcsh", "python", "python2", "python3",
		"node", "deno", "bun", "ruby", "irb", "perl", "php", "lua", "tclsh", "osascript", "pwsh", "powershell", "awk",
		"gawk", "sed", "eval", "exec", "source", ".", "xargs", "parallel", "env", "sudo", "su", "doas", "nohup",
		"nice", "timeout", "time", "watch", "command", "builtin", "find", "fd", "script", "expect", "tmux", "screen",
		"npx", "bunx", "uvx", "pnpm dlx", "pnpm exec", "npm exec", "yarn dlx", "yarn exec", "uv run", "pipx",
		"poetry run", "bundle exec", "go run", "git -c", "docker run", "docker exec", "podman run", "podman exec",
		"kubectl exec", "claude", "codex", "copilot", "gemini", "ssh", "sqlite3", "vi", "vim", "nvim", "ex", "view", "emacs",
		"gdb", "lldb", "psql", "mysql", "r", "rscript", "julia", "swift", "java", "jshell", "git bisect", "arch",
		"caffeinate", "xcrun", "stdbuf", "flock", "sandbox-exec", "chroot", "setsid", "pkexec", "runuser", "systemd-inhibit", "ionice", "chrt", "taskset",
		"setpriv", "prlimit", "unshare", "nsenter", "firejail"),
	nv(NeverDelete, "rm", "rmdir", "unlink", "shred", "srm", "trash", "git rm", "git clean", "git reset",
		"git restore", "git rebase", "git filter-branch", "git filter-repo", "git reflog", "git update-ref",
		"git replace", "git gc", "git prune", "git stash drop", "git stash clear", "git worktree remove",
		"git worktree prune", "kubectl delete", "terraform destroy", "helm uninstall"),
	[]never{
		{group: NeverDelete, prefix: []string{"git", "branch"}, args: []string{"-d", "-D", "--delete", "-m", "-M", "--move", "-f", "--force"}},
		{group: NeverDelete, prefix: []string{"git", "tag"}, args: []string{"-d", "--delete", "-f", "--force"}},
		{group: NeverDelete, prefix: []string{"git", "commit"}, args: []string{"--amend"}},
		{group: NeverDelete, prefix: []string{"git", "checkout"}, args: []string{"-f", "--force", "-B", "--", "."}},
		{group: NeverDelete, prefix: []string{"git", "switch"}, args: []string{"-f", "--force", "--discard-changes", "-C", "--force-create"}},
		{group: NeverInterpreter, prefix: []string{"make"}, args: []string{"--eval"}},
		{group: NeverOutside, prefix: []string{"git"}, args: []string{"--output"}},
	},
	nv(NeverNetwork, "curl", "wget", "http", "https", "xh", "nc", "ncat", "netcat", "socat", "telnet", "scp",
		"sftp", "ftp", "rsync", "git clone", "git fetch", "git remote", "git ls-remote", "git submodule", "npm ci", "go mod download", "uv sync", "bundle install",
		"npm install", "npm i", "npm add", "npm update", "yarn add", "yarn install", "pnpm add", "pnpm install",
		"pnpm i", "bun add", "bun install", "pip", "pip3", "uv pip", "uv add", "poetry add", "go get", "go install",
		"cargo install", "cargo add", "gem install", "brew", "apt", "apt-get", "docker pull", "open", "xdg-open"),
	nv(NeverSecret, "security", "secret-tool", "kwallet-query", "gh auth", "git config", "git credential", "ssh-keygen", "ssh-add", "gpg", "op",
		"pass", "printenv", "export", "aws", "gcloud", "az", "npm login", "npm token", "npm adduser", "docker login",
		"vault", "keychain", "cat", "head", "tail", "less", "more", "bat", "strings", "xxd", "od", "hexdump",
		"base64", "grep", "rg", "ag", "git send-email", "jq", "sort", "diff", "nl", "tac"),
	nv(NeverOutside, "cp", "mv", "tee", "ln", "dd", "install", "truncate", "touch", "mkdir", "ditto", "tar", "unzip",
		"zip", "patch"),
	nv(NeverWiring, "chmod", "chown", "chgrp", "chflags", "xattr", "setfacl", "umask", "launchctl", "systemctl", "systemd-run", "busctl", "gdbus", "dbus-send", "gio", "crontab",
		"defaults", "git hook", "git init", "admiral setup", "admiral service", "admiral config", "admiral fleet",
		"admiral pair", "admiral devices", "admiral hook", "admiral guard", "admiral mcp", "admiral statusline",
		"admiral update", "admiral completion", "admiral codex-pane", "admiral copilot-pane", "gh extension install", "gh alias set", "gh config set"),
	// PowerShell cmdlets with their default aliases, and Windows programs, judged on every platform.
	nv(NeverDelete, "remove-item", "del", "erase", "rd", "ri"),
	nv(NeverNetwork, "invoke-webrequest", "iwr", "invoke-restmethod", "irm", "certutil", "bitsadmin", "winget"),
	nv(NeverInterpreter, "invoke-expression", "iex", "invoke-command", "icm", "start-process", "saps", "start", "cmd", "wsl"),
	nv(NeverOutside, "set-content", "sc", "robocopy", "copy-item", "cpi", "copy", "move-item", "mi", "move",
		"rename-item", "rni", "new-item", "ni", "out-file", "add-content", "clear-content"),
	nv(NeverSecret, "cmdkey", "get-content", "gc", "select-string", "sls"),
	nv(NeverWiring, "set-executionpolicy", "reg", "schtasks", "icacls"),
)

// interpreterStems catch the versioned names of interpreters, such as python3.12 or node22.
var interpreterStems = []string{"python", "node", "ruby", "perl", "php", "lua", "pypy"}

// shellRule is a command rule as a never-list check reads it: the words it names, and whether it covers every
// command that starts with them or only that exact command.
type shellRule struct {
	words  []string
	prefix bool
}

// place is where a rule's paths are judged: Admiral's home, and the ship whose report and inbox are its own.
type place struct{ home, ship string }

// refuseShell is the never list's reason to refuse r, or "" when it may become an allow rule.
func refuseShell(r shellRule, at place) string {
	if len(r.words) == 0 {
		return "it would allow every command"
	}
	if strings.Contains(r.words[0], "=") {
		return refusal(NeverInterpreter, "sets the environment for the command")
	}
	// A case-insensitive disk runs RM and Python3 as rm and python3.
	words := make([]string, len(r.words))
	for i, w := range r.words {
		words[i] = strings.ToLower(w)
	}
	words[0] = programName(words[0])
	for _, stem := range interpreterStems {
		if strings.HasPrefix(words[0], stem) {
			return refusal(NeverInterpreter, words[0])
		}
	}
	if len(words) > 1 && strings.ContainsAny(words[1][:min(1, len(words[1]))], "-+") {
		for _, n := range neverList {
			if len(n.prefix) > 1 && n.prefix[0] == words[0] {
				return refusal(n.group, "an option before the subcommand hides what it runs")
			}
		}
	}
	for _, n := range neverList {
		if len(n.args) > 0 && len(n.prefix) == 1 && n.prefix[0] == words[0] {
			// An option every subcommand takes: refused where the command carries it, not for the program as a whole.
			if slices.ContainsFunc(r.words[1:], func(w string) bool { return carries(w, n.args) }) {
				return refusal(n.group, strings.Join(n.args, " "))
			}
			continue
		}
		if r.prefix {
			// A prefix rule allows everything under it, so it is refused when it reaches any never-listed command.
			if hasPrefix(words, n.prefix) || hasPrefix(n.prefix, words) {
				return refusal(n.group, strings.Join(n.prefix, " "))
			}
			continue
		}
		if hasPrefix(words, n.prefix) && (len(n.args) == 0 || slices.ContainsFunc(r.words[len(n.prefix):], func(w string) bool { return carries(w, n.args) })) {
			return refusal(n.group, strings.Join(n.prefix, " "))
		}
	}
	for _, w := range r.words[1:] {
		if why := refusePathWord(w, at); why != "" {
			return why
		}
		if !strings.ContainsAny(w, `/\`) {
			continue
		}
		for _, s := range otherSpellings(w) {
			if why := refusePathWord(s, at); why != "" {
				return why
			}
		}
	}
	return ""
}

// refuseCommandText is the never list's reason to leave one command as it would run, or "". A rule names only the
// identifier, which leaves out the options.
func refuseCommandText(identifier, text string) string {
	words, ok := splitWords(text)
	if !ok {
		return "Admiral can't read the command"
	}
	if strings.Contains(words[0], "=") {
		return refusal(NeverInterpreter, "sets the environment for the command")
	}
	lower := make([]string, len(words))
	for i, w := range words {
		lower[i] = strings.ToLower(w)
	}
	lower[0] = programName(lower[0])
	// A wrapper runs a command the never list would not see, and another path may be another binary.
	if program, _, _ := strings.Cut(identifier, " "); !strings.EqualFold(program, words[0]) {
		return "the command does not start with the program the rule names"
	}
	optionFirst := len(words) > 1 && strings.ContainsAny(words[1][:min(1, len(words[1]))], "-+")
	for _, n := range neverList {
		switch {
		case n.prefix[0] != lower[0]:
		case optionFirst && len(n.prefix) > 1:
			return refusal(n.group, "an option before the subcommand hides what it runs")
		case len(n.args) > 0 && hasPrefix(lower, n.prefix) &&
			slices.ContainsFunc(words[len(n.prefix):], func(w string) bool { return carries(w, n.args) }):
			return refusal(n.group, strings.Join(n.args, " "))
		}
	}
	return ""
}

// writesOutput is whether a git command names --output, which writes a file wherever it points.
func writesOutput(words []string) bool {
	return programName(words[0]) == "git" &&
		slices.ContainsFunc(words[1:], func(w string) bool { return carries(w, []string{"--output"}) })
}

// fold spells a path one way for every platform's rules: lower case, and one / between its parts.
// A ".." stays, so that refusePath still sees it.
func fold(p string) string {
	p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	for strings.Contains(p, "//") || strings.Contains(p, "/./") {
		p = strings.ReplaceAll(strings.ReplaceAll(p, "/./", "/"), "//", "/")
	}
	return p
}

// programName is the program a word runs, as Windows reads it too: C:\x\GH.EXE is gh.
func programName(w string) string {
	name := path.Base(fold(w))
	switch ext := path.Ext(name); ext {
	case ".exe", ".cmd", ".bat", ".com", ".ps1":
		return strings.TrimSuffix(name, ext)
	}
	return name
}

func refusal(group, what string) string { return "on the never list (" + group + "): " + what }

func hasPrefix(words, prefix []string) bool {
	return len(words) >= len(prefix) && slices.Equal(words[:len(prefix)], prefix)
}

// carries is whether word is one of flags, as itself, with =value, or inside a cluster of short flags.
func carries(word string, flags []string) bool {
	for _, f := range flags {
		switch {
		case word == f, strings.HasPrefix(f, "--") && strings.HasPrefix(word, f+"="):
			return true
		// Git takes any unambiguous prefix of a long option, so three letters after the dashes count.
		case strings.HasPrefix(f, "--") && strings.HasPrefix(word, "--") && len(word) >= 5 &&
			strings.HasPrefix(f, strings.SplitN(word, "=", 2)[0]):
			return true
		case len(f) == 2 && f[0] == '-' && f[1] != '-' && len(word) > 2 && word[0] == '-' && word[1] != '-' &&
			strings.ContainsRune(word[1:], rune(f[1])):
			return true
		}
	}
	return false
}

var secretMarks = []string{".ssh", ".aws", ".gnupg", ".netrc", ".git-credentials", ".npmrc", ".pypirc", ".kube",
	".docker", ".config/gh", ".config/gcloud", ".azure", "id_rsa", "id_ed25519", "id_ecdsa", ".env", ".pem", ".p12",
	".pfx", ".key", "credential", "secret", "token", "keychain", "password", "passwd", "github cli"}

var wiringMarks = []string{".claude", ".codex", ".copilot", ".git/hooks", ".git/config", ".gitconfig", ".admiral",
	"admiral.rules", "allow-rules.json", "settings.json", "permissions-config.json", ".bashrc", ".zshrc", ".profile",
	".zprofile", ".bash_profile", ".zshenv", "launchagents", "profile.ps1", "documents/powershell",
	"documents/windowspowershell", "start menu/programs/startup"}

// refusePathWord refuses an argument that names a secret or Admiral's or a harness's wiring.
func refusePathWord(w string, at place) string {
	lw := fold(w)
	for _, m := range secretMarks {
		if strings.Contains(lw, m) {
			return refusal(NeverSecret, w)
		}
	}
	if adm := admiralPath(drivePath(w), at); adm == admiralOther {
		return refusal(NeverWiring, w)
	} else if adm != notAdmiral {
		return ""
	}
	for _, m := range wiringMarks {
		if strings.Contains(lw, m) {
			return refusal(NeverWiring, w)
		}
	}
	return ""
}

type admiralPlace int

const (
	notAdmiral   admiralPlace = iota
	admiralOwn                // the ship's own report and inbox: the files it may write
	admiralOther              // anything else in Admiral's home, its proposals included
)

// admiralPath refuses a path that is in Admiral's home as spelled or as it resolves, unless both are the ship's own:
// a link outside the home can be pointed elsewhere after its rule is saved, and one inside it can lead out.
func admiralPath(p string, at place) admiralPlace {
	if at.home == "" || !filepath.IsAbs(p) {
		return notAdmiral
	}
	// A path that can't be resolved can't be shown to lie outside the home, so it is refused.
	home, err := pathid.Resolve(at.home)
	if err != nil {
		return admiralOther
	}
	got := placeOf(p, "*?[", home, at)
	// A [ may be a folder's own name, a junction included, so the path is also read without it as a glob.
	if got != admiralOther && strings.Contains(p, "[") {
		got = max(got, placeOf(p, "*?", home, at))
	}
	return got
}

// placeOf is admiralPath for one reading of p: globs are the characters that make a segment a glob.
func placeOf(p, globs, home string, at place) admiralPlace {
	head, tail := splitGlob(p, globs)
	if tail != "" {
		// A UNC glob is refused before anything on the share is opened.
		if len(filepath.VolumeName(p)) > 2 {
			return admiralOther
		}
		// A glob above the home can match into it.
		if over, err := pathid.Inside(home, head); err != nil || over {
			return admiralOther
		}
	}
	inside, err := pathid.Inside(head, home)
	if err != nil {
		return admiralOther
	}
	spelled, under := below(at.home, p)
	if !under {
		spelled, under = below(home, p)
	}
	if !inside && !under {
		return notAdmiral
	}
	// below cleans a ".." by spelling, which says nothing about where one after a link leads.
	if !inside || !under || strings.Contains(p, "..") {
		return admiralOther
	}
	real, err := pathid.Resolve(head)
	if err != nil {
		return admiralOther
	}
	real = filepath.Join(real, tail)
	// Inside can know the home by file identity under a spelling Rel doesn't, such as another letter case on a Mac.
	if rel, ok := below(home, real); ok && ownFile(spelled, at.ship) && ownFile(rel, at.ship) {
		return admiralOwn
	}
	return admiralOther
}

// below is p relative to root by spelling alone, and whether it stays inside.
func below(root, p string) (string, bool) {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(p))
	return rel, err == nil && filepath.IsLocal(rel)
}

// ownFile is whether rel, a path below Admiral's home, is the ship's report or in its inbox.
func ownFile(rel, ship string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// A glob in the segment that picks the ship or the Admiral session could match any of them.
	for _, seg := range parts[:min(len(parts), 2)] {
		if strings.ContainsAny(seg, "*?[") {
			return false
		}
	}
	// Segments compare folded: a case-insensitive disk finds inbox/_ADMIRAL at inbox/_admiral.
	switch {
	case ship == "" || len(parts) < 2:
		return false
	case len(parts) == 2:
		return strings.EqualFold(parts[0], "reports") && strings.EqualFold(parts[1], ship+".json")
	}
	return strings.EqualFold(parts[0], "inbox") && strings.EqualFold(parts[1], ship) && !strings.EqualFold(parts[1], "_admiral")
}

// refusePath refuses a file rule's path unless it stays in the worktree or in the ship's own report and inbox paths.
// rel is a path relative to the ship's working directory; abs is an absolute one. Exactly one is set.
func refusePath(rel, abs string, at place) string {
	if abs != "" {
		if why := refusePathWord(abs, at); why != "" {
			return why
		}
		if admiralPath(abs, at) == admiralOwn && !strings.Contains(abs, "..") {
			return ""
		}
		return refusal(NeverOutside, abs)
	}
	slashed := fold(rel)
	if rel == "" || strings.HasPrefix(rel, "~") || strings.HasPrefix(rel, "$") || strings.HasPrefix(slashed, "/") {
		return refusal(NeverOutside, rel)
	}
	for _, part := range strings.Split(slashed, "/") {
		if part == ".." {
			return refusal(NeverOutside, rel)
		}
	}
	if why := refusePathWord(rel, at); why != "" {
		return why
	}
	if strings.Contains(rel, `\`) {
		return "Claude Code never matches a backslash in a relative rule: write it with /"
	}
	if everyFile(slashed) {
		parts := strings.Split(slashed, "/")
		// Only "**" reaches the top-level files from above the last part.
		if slices.ContainsFunc(parts[:len(parts)-1], func(seg string) bool { return seg != "" && seg != "." && seg != "**" }) {
			return "it names no file or folder"
		}
		return "it would allow every file"
	}
	if respelled(rel) {
		return refusedSpelling + rel
	}
	return ""
}

const refusedSpelling = "Windows may open a part of it under another name: "

// everyFile is whether a relative glob names no folder or file, so it matches them all.
func everyFile(slashed string) bool {
	return !slices.ContainsFunc(strings.Split(slashed, "/"), func(seg string) bool {
		return seg != "." && strings.Trim(seg, "*? ") != ""
	})
}

// splitWords splits a command into its words the way a shell would, and refuses one that does more than run one
// command: a pipe, a list, a redirect, a substitution or an expansion.
func splitWords(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
			inWord = true
		case c == '"':
			j := i + 1
			for ; j < len(s) && s[j] != '"'; j++ {
				if strings.IndexByte("$`\\", s[j]) >= 0 {
					return nil, false
				}
			}
			if j == len(s) {
				return nil, false
			}
			cur.WriteString(s[i+1 : j])
			i = j
			inWord = true
		case c == ' ' || c == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case strings.IndexByte(";&|<>()$`\\\n\r{}!#", c) >= 0:
			return nil, false
		default:
			if c < 0x20 || c == 0x7f {
				return nil, false
			}
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, len(words) > 0
}
