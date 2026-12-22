// Runners are programs handed a command to run: systemd-run, launchctl, tmux, script and parallel. The guard
// judges that command with its ordinary rules, and refuses it where it cannot read it.
package cli

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// runners start their command from their own flags, so the wrapper table cannot skip to it.
var runners map[string]func(handed, []string) string

// The tables are filled here because what they judge leads back to them.
func init() {
	runners = map[string]func(handed, []string) string{
		"systemd-run": handed.systemdRun,
		"launchctl":   handed.launchctl,
		"tmux":        handed.tmux,
		"script":      handed.script,
	}
	tmuxCommands = allTmuxCommands()
}

// handed is where on the line a runner was found.
type handed struct {
	g        guardCheck
	c        *syntax.CallExpr
	redirs   []*syntax.Redirect
	line     *lineText
	depth    int
	viaXargs bool
}

func (h handed) deeper() handed {
	h.depth++
	return h
}

// argv judges words that run as a program and its arguments.
func (h handed) argv(words []string) string {
	if h.depth > maxShellDepth {
		return ruleUnparsed
	}
	if len(words) == 0 {
		return h.nothing()
	}
	return h.g.runWords(h.c, words, h.redirs, h.line, h.depth, h.viaXargs)
}

// text judges a line that a shell reads.
func (h handed) text(text string) string {
	if strings.TrimSpace(text) != "" {
		if r := h.g.script(h.c, text, h.line, h.depth); r != "" {
			return r
		}
	}
	return h.nothing() // xargs may put stdin into the line
}

// nothing is a runner with no command of its own: under xargs, stdin supplies one.
func (h handed) nothing() string {
	if h.viaXargs {
		return ruleShellScript
	}
	return ""
}

// elsewhere judges a command that runs in another process, so what it changes ends with it.
func (h handed) elsewhere(moved, startup bool, judge func() string) string {
	wasMoved, wasStartup := h.g.st.moved, h.g.st.startup
	h.g.st.moved = wasMoved || moved
	h.g.st.startup = wasStartup || startup
	r := judge()
	h.g.st.moved, h.g.st.startup = wasMoved, wasStartup
	return r
}

// noStdin is for a runner whose command does not read the line's stdin.
func (h handed) noStdin() (restore func()) {
	was := h.g.st.stdinOK
	h.g.st.stdinOK = false
	return func() { h.g.st.stdinOK = was }
}

// flagTable lists every flag of a program: short and bare are the letters that take a value and that take none.
type flagTable struct {
	short, bare    string
	long, longBare []string
	optional       map[string]func(next string) bool // flags that take the next word only when it fits
}

type flagValue struct{ name, value string }

type flagValues []flagValue

func (f flagValues) has(names ...string) bool {
	return slices.ContainsFunc(f, func(v flagValue) bool { return slices.Contains(names, v.name) })
}

func (f flagValues) values(names ...string) []string {
	var out []string
	for _, v := range f {
		if slices.Contains(names, v.name) {
			out = append(out, v.value)
		}
	}
	return out
}

// readFlags stops at the first word that is not a flag. unknown reports a flag the table lacks with a word after it.
func readFlags(t flagTable, args []string) (flags flagValues, rest []string, unknown bool) {
	next := func() string {
		if len(args) == 0 {
			return ""
		}
		v := args[0]
		args = args[1:]
		return v
	}
	optional := func(name, inline string) {
		if inline == "" && len(args) > 0 && t.optional[name](args[0]) {
			inline = next()
		}
		flags = append(flags, flagValue{name, inline})
	}
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			return flags, args[1:], unknown
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		args = args[1:]
		if a[1] == '-' {
			name, v, has := strings.Cut(a[2:], "=")
			switch {
			case t.optional[name] != nil:
				optional(name, v)
				continue
			case slices.Contains(t.long, name):
				if !has {
					v = next()
				}
			case !slices.Contains(t.longBare, name):
				unknown = unknown || len(args) > 0
			}
			flags = append(flags, flagValue{name, v})
			continue
		}
	cluster:
		for j := 1; j < len(a); j++ {
			name := a[j : j+1]
			switch {
			case t.optional[name] != nil:
				optional(name, a[j+1:])
				break cluster
			case strings.Contains(t.short, name):
				v := a[j+1:]
				if v == "" {
					v = next()
				}
				flags = append(flags, flagValue{name, v})
				break cluster
			case strings.Contains(t.bare, name):
				flags = append(flags, flagValue{name: name})
			default:
				unknown = unknown || len(args) > 0
				break cluster
			}
		}
	}
	return flags, args, unknown
}

// startupWord reports NAME or NAME=value that sets a shell's startup file, or whose name is not shown.
func startupWord(word string) bool {
	name, _, _ := strings.Cut(word, "=")
	return hasPlaceholder(name) || slices.Contains(startupNames, name)
}

var startupInProperty = regexp.MustCompile(`(^|[\s"'])(BASH_ENV|ENV|ZDOTDIR)($|[\s"'=])`)

var systemdRunFlags = flagTable{
	short: "HMEpuC",
	bare:  "hrtTPqGdSvR",
	long: []string{"host", "machine", "capsule", "unit", "property", "description", "slice", "uid", "gid", "nice", "working-directory", "setenv",
		"service-type", "on-active", "on-boot", "on-startup", "on-unit-active", "on-unit-inactive", "on-calendar", "timer-property",
		"path-property", "socket-property", "background", "expand-environment", "job-mode", "output", "json", "root-directory"},
	longBare: []string{"help", "version", "user", "system", "scope", "slice-inherit", "remain-after-exit", "send-sighup", "same-dir", "pty",
		"pty-late", "pipe", "quiet", "shell", "collect", "wait", "no-block", "no-ask-password", "no-pager", "ignore-failure",
		"on-timezone-change", "on-clock-change", "verbose", "same-root-dir", "tty"},
}

func (h handed) systemdRun(args []string) string {
	flags, cmd, unknown := readFlags(systemdRunFlags, args)
	if unknown || flags.has("S", "shell") {
		return ruleShellScript
	}
	startup := slices.ContainsFunc(flags.values("E", "setenv"), startupWord)
	chdir := flags.has("working-directory", "root-directory")
	for _, p := range flags.values("p", "property", "timer-property", "path-property", "socket-property") {
		name, value, _ := strings.Cut(p, "=")
		if hasPlaceholder(p) || strings.HasPrefix(name, "Exec") {
			return ruleShellScript // the property is a command of its own
		}
		switch name {
		case "WorkingDirectory", "RootDirectory":
			chdir = true
		case "EnvironmentFile":
			startup = true
		case "Environment", "PassEnvironment":
			startup = startup || startupInProperty.MatchString(value)
		}
	}
	expands := !slices.ContainsFunc(flags.values("expand-environment"), func(v string) bool {
		return slices.Contains([]string{"no", "false", "0", "off", "n", "f"}, strings.ToLower(v))
	})
	sameDir := flags.has("scope", "same-dir", "d") && !chdir
	r := h.elsewhere(!sameDir, startup, func() string { return h.argv(cmd) })
	if r == "" && expands && slices.ContainsFunc(cmd, func(w string) bool { return strings.Contains(w, "$") }) {
		return ruleShellScript // systemd expands it after the guard has read it
	}
	return r
}

var launchctlSubmitFlags = flagTable{short: "lpoe"}

func (h handed) launchctl(args []string) string {
	if len(args) == 0 {
		return h.nothing()
	}
	var cmd []string
	switch sub := args[0]; {
	case hasPlaceholder(sub):
		return ruleShellScript
	case sub == "submit":
		flags, rest, unknown := readFlags(launchctlSubmitFlags, args[1:])
		if unknown {
			return ruleShellScript
		}
		cmd = rest
		if p := flags.values("p"); len(p) > 0 {
			// -p is the program that runs; the command's first word is only its argv[0].
			cmd = append([]string{p[len(p)-1]}, rest[min(1, len(rest)):]...)
		}
	case sub == "asuser" || sub == "bsexec":
		cmd = args[min(2, len(args)):]
	default:
		return ""
	}
	defer h.noStdin()()
	h.redirs = nil
	return h.elsewhere(true, false, func() string { return h.argv(cmd) })
}

// macOS and util-linux read script's flags differently: -t takes the next word only on macOS.
var scriptReadings = []flagTable{
	{short: "tF", bare: "adefkpqr"}, // some BSD releases give -F a pipe name
	{short: "tT", bare: "adeFfkpqr"},
	{short: "EIOBTmoc", bare: "aefqthV",
		long:     []string{"echo", "log-in", "log-out", "log-io", "log-timing", "logging-format", "output-limit", "command"},
		longBare: []string{"append", "return", "flush", "force", "quiet", "timing", "version", "help"}},
}

func (h handed) script(args []string) string {
	// util-linux takes -c anywhere before --.
	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	} else if r := h.text(strings.Join(args[end+1:], " ")); r != "" {
		return r
	}
	for i := 0; i < end; i++ {
		line, ok := "", false
		switch a := args[i]; {
		case strings.HasPrefix(a, "--command="):
			line, ok = strings.TrimPrefix(a, "--command="), true
		case a == "--command":
			ok = true
		case len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "c"):
			_, line, _ = strings.Cut(a, "c")
			ok = true
		}
		if ok && line == "" && i+1 < len(args) {
			line = args[i+1]
		}
		if ok {
			if r := h.text(line); r != "" {
				return r
			}
		}
	}
	for _, table := range scriptReadings {
		_, rest, _ := readFlags(table, args)
		read := args[:len(args)-len(rest)]
		if len(read) == 0 || read[len(read)-1] != "--" {
			rest = rest[min(1, len(rest)):] // the file
			if len(rest) > 0 && rest[0] == "--" {
				rest = rest[1:]
			}
		}
		if r := h.argv(rest); r != "" {
			return r
		}
	}
	return ""
}

func notAFlag(s string) bool { return !strings.HasPrefix(s, "-") }

func isNumber(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// parallelFlags follows options_hash in GNU parallel's source. --arg-sep and --arg-file-sep are left out, so
// they are refused: they change which words are the command.
var parallelFlags = flagTable{
	short: "DIUjJSPdsanNCLEBWH",
	bare:  "mXvgku0qMhVxrpTtY",
	long: []string{"debug", "sql", "sqlmaster", "sqlworker", "sqlandworker", "joblog", "jl", "results", "result", "res", "parens", "rpl",
		"extensionreplace", "er", "basenamereplace", "bnr", "dirnamereplace", "dnr", "basenameextensionreplace", "bner", "seqreplace",
		"slotreplace", "jobs", "delay", "sshdelay", "load", "nice", "tagstring", "tag-string", "ctagstring", "ctag-string", "sshlogin",
		"sshloginfile", "slf", "ssh", "transfer-file", "transferfile", "transfer-files", "transferfiles", "tf", "return", "trc", "basefile",
		"bf", "template", "tmpl", "workdir", "work-dir", "wd", "rsync-opts", "rsyncopts", "tmpdir", "tempdir", "use-compress-program",
		"compress-program", "use-decompress-program", "decompress-program", "trim", "env", "profile", "linkinputsource",
		"xapplyinputsource", "halt-on-error", "halt", "limit", "memfree", "memsuspend", "retries", "timeout", "termseq", "term-seq",
		"max-procs", "delimiter", "max-chars", "arg-file", "max-args", "maxargs", "max-replace-args", "colsep", "col-sep", "minversion",
		"min-version", "semaphoretimeout", "st", "semaphorename", "id", "recstart", "recend", "block", "block-size", "blocksize",
		"blocktimeout", "block-timeout", "bt", "header", "shard", "bin", "groupby", "group-by", "filter", "parset"},
	longBare: []string{"xargs", "resume", "resume-failed", "resumefailed", "retry-failed", "retryfailed", "silent", "keep-order",
		"keeporder", "no-keep-order", "nokeeporder", "nok", "no-k", "group", "ungroup", "linebuffer", "linebuffered", "line-buffer",
		"line-buffered", "lb", "tmux", "tmuxpane", "null", "quote", "plus", "noswap", "max-line-length-allowed", "number-of-cpus",
		"number-of-sockets", "number-of-cores", "number-of-threads", "use-sockets-instead-of-threads", "use-cores-instead-of-threads",
		"use-cpus-instead-of-cores", "shellquote", "shell_quote", "shell-quote", "tag", "ctag", "onall", "nonall", "filter-hosts",
		"filterhosts", "filter-host", "controlmaster", "transfer", "cleanup", "ctrlc", "ctrl-c", "noctrlc", "no-ctrlc", "no-ctrl-c",
		"compress", "tty", "dry-run", "dryrun", "dr", "progress", "eta", "bar", "shuf", "recordenv", "record-env", "session", "plain",
		"tollef", "gnu", "link", "xapply", "bibtex", "citation", "wc", "willcite", "will-cite", "nn", "nonotice", "no-notice",
		"no-run-if-empty", "csv", "help", "interactive", "verbose", "version", "show-limits", "showlimits", "exit", "semaphore", "fg",
		"bg", "wait", "shebang", "hashbang", "internal-pipe-means-argfiles", "skip-first-line", "bug", "pipe", "spreadstdin", "robin",
		"round-robin", "roundrobin", "regexp", "regex", "remove-rec-sep", "removerecsep", "rrs", "files", "output-as-files",
		"outputasfiles", "pipepart", "pipe-part", "tee", "hgrp", "hostgrp", "hostgroup", "hostgroups", "embed"},
	optional: map[string]func(string) bool{
		"i": notAFlag, "replace": notAFlag, "e": notAFlag, "eof": notAFlag, "l": isNumber, "max-lines": isNumber,
	},
}

var parallelSeparators = []string{":::", "::::", ":::+", "::::+"}

var parallelReplacement = regexp.MustCompile(`\{=.*?=\}|\{[^{}\s,;]*\}`)

// parallel judges the line parallel builds. The caller goes on to judge it word by word as well.
func (h handed) parallel(args []string) string {
	flags, rest, unknown := readFlags(parallelFlags, args)
	if unknown {
		return ruleShellScript
	}
	end := slices.IndexFunc(rest, func(w string) bool { return slices.Contains(parallelSeparators, w) })
	if end < 0 {
		end = len(rest)
	}
	cmd, inputs := rest[:end], rest[end:]
	startup := slices.ContainsFunc(flags.values("env"), startupWord)
	moved := flags.has("workdir", "work-dir", "wd", "S", "sshlogin", "sshloginfile", "slf")
	return h.elsewhere(moved, startup, func() string {
		if len(cmd) == 0 {
			if flags.has("version", "V", "help", "h", "citation", "bibtex", "number-of-cpus", "number-of-cores") {
				return ""
			}
			return h.parallelValues(flags, inputs)
		}
		line := strings.Join(cmd, " ")
		replaced := false
		if parallelReplacement.MatchString(line) {
			line, replaced = parallelReplacement.ReplaceAllLiteralString(line, placeholder+splitMark), true
		}
		custom := flags.values("I", "i", "replace", "U", "extensionreplace", "er", "basenamereplace", "bnr", "dirnamereplace", "dnr",
			"basenameextensionreplace", "bner", "seqreplace", "slotreplace", "rpl")
		for _, s := range custom {
			s, _, _ = strings.Cut(s, " ")
			if s != "" && strings.Contains(line, s) {
				line, replaced = strings.ReplaceAll(line, s, placeholder+splitMark), true
			}
		}
		if !replaced {
			line += " " + placeholder + splitMark
		}
		return h.text(line)
	})
}

// parallelValues is parallel with no command: each value after ::: is one.
func (h handed) parallelValues(flags flagValues, inputs []string) string {
	if len(inputs) == 0 || flags.has("a", "arg-file") {
		return ruleShellScript
	}
	for _, v := range inputs {
		switch v {
		case "::::", "::::+":
			return ruleShellScript
		case ":::", ":::+":
			continue
		}
		if r := h.text(v); r != "" {
			return r
		}
	}
	return ""
}

var tmuxGlobalFlags = flagTable{short: "cfLST", bare: "2CDhlNuVv"}

type tmuxCommand struct {
	alias string
	flags flagTable
	judge func(handed, flagValues, []string) string
}

var tmuxCommands map[string]tmuxCommand

// allTmuxCommands lists every command, so a prefix resolves as tmux resolves it. Flags are listed only for the
// commands that are judged: tmux 3.8's, with split-pane from older releases.
func allTmuxCommands() map[string]tmuxCommand {
	return map[string]tmuxCommand{
		"new-session":    {"new", flagTable{short: "ceFfnstxy", bare: "AdDEPX"}, handed.tmuxSession},
		"new-window":     {"neww", flagTable{short: "ceFnt", bare: "abdEkPS"}, handed.tmuxProgram},
		"new-pane":       {"newp", flagTable{short: "BceFlmpsSRTxyXYt", bare: "AbCDdfhIkKLMOPvWZ"}, handed.tmuxProgram},
		"split-window":   {"splitw", flagTable{short: "BceFlmpsSRTt", bare: "bdefhIklPvWZ"}, handed.tmuxProgram},
		"split-pane":     {"splitp", flagTable{short: "BceFlmpsSRTt", bare: "bdfhIklPvWZ"}, handed.tmuxProgram},
		"respawn-pane":   {"respawnp", flagTable{short: "cet", bare: "Ek"}, handed.tmuxProgram},
		"respawn-window": {"respawnw", flagTable{short: "cet", bare: "Ek"}, handed.tmuxProgram},
		"display-popup":  {"popup", flagTable{short: "bcdehsStTwxy", bare: "BCEkN"}, handed.tmuxProgram},
		"run-shell":      {"run", flagTable{short: "cdt", bare: "bCE"}, handed.tmuxRunShell},
		"if-shell":       {"if", flagTable{short: "t", bare: "bF"}, handed.tmuxIfShell},
		"pipe-pane":      {"pipep", flagTable{short: "t", bare: "IOo"}, handed.tmuxPipePane},
		"detach-client":  {"detach", flagTable{short: "Est", bare: "aP"}, handed.tmuxDetach},
		"bind-key":       {"bind", flagTable{short: "TN", bare: "nr"}, handed.tmuxBind},
		"set-hook":       {"", flagTable{short: "Bt", bare: "agpERTuw"}, handed.tmuxHook},
		"confirm-before": {"confirm", flagTable{short: "cpt", bare: "by"}, handed.tmuxTemplate},
		"command-prompt": {"", flagTable{short: "IptT", bare: "1CbeFiklNP"}, handed.tmuxTemplate},
		"display-menu":   {"menu", flagTable{short: "bcCHsStTxy", bare: "MO"}, handed.tmuxMenu},
		"choose-buffer":  {"", flagTable{short: "FfKOt", bare: "kNrZ"}, handed.tmuxTemplate},
		"choose-client":  {"", flagTable{short: "FfKOt", bare: "hikNrZ"}, handed.tmuxTemplate},
		"choose-tree":    {"", flagTable{short: "FfKOt", bare: "GhkNrswZ"}, handed.tmuxTemplate},
		// tmux's default command-alias entries for choose-tree.
		"choose-window":     {"", flagTable{short: "FfKOt", bare: "GhkNrswZ"}, handed.tmuxTemplate},
		"choose-session":    {"", flagTable{short: "FfKOt", bare: "GhkNrswZ"}, handed.tmuxTemplate},
		"customize-mode":    {"", flagTable{short: "Fft", bare: "kNZ"}, handed.tmuxTemplate},
		"display-panes":     {"displayp", flagTable{short: "dst", bare: "bkNZ"}, handed.tmuxTemplate},
		"switch-mode":       {"", flagTable{short: "Ft", bare: "kswZ"}, handed.tmuxTemplate},
		"set-option":        {"set", flagTable{short: "t", bare: "aFgopqsuUw"}, handed.tmuxSetOption},
		"set-window-option": {"setw", flagTable{short: "t", bare: "aFgoqu"}, handed.tmuxSetOption},
		"send-keys":         {"send", flagTable{short: "cNt", bare: "FHKlMRX"}, handed.tmuxSendKeys},
		"set-buffer":        {"setb", flagTable{short: "bnt", bare: "aw"}, handed.tmuxSetBuffer},
		"set-environment":   {"setenv", flagTable{short: "t", bare: "Fhgru"}, handed.tmuxSetEnvironment},
		"source-file":       {"source", flagTable{short: "t", bare: "Fnqv"}, handed.tmuxSourceFile},

		"attach-session": {alias: "attach"}, "break-pane": {alias: "breakp"}, "capture-pane": {alias: "capturep"},
		"clear-history": {alias: "clearhist"}, "clear-prompt-history": {alias: "clearphist"}, "clock-mode": {}, "copy-mode": {},
		"delete-buffer": {alias: "deleteb"}, "display-message": {alias: "display"}, "find-window": {alias: "findw"},
		"has-session": {alias: "has"}, "join-pane": {alias: "joinp"}, "kill-pane": {alias: "killp"}, "kill-server": {},
		"kill-session": {}, "kill-window": {alias: "killw"}, "last-pane": {alias: "lastp"}, "last-window": {alias: "last"},
		"link-window": {alias: "linkw"}, "list-buffers": {alias: "lsb"}, "list-clients": {alias: "lsc"},
		"list-commands": {alias: "lscm"}, "list-keys": {alias: "lsk"}, "list-panes": {alias: "lsp"}, "list-sessions": {alias: "ls"},
		"list-windows": {alias: "lsw"}, "load-buffer": {alias: "loadb"}, "lock-client": {alias: "lockc"}, "lock-server": {alias: "lock"},
		"lock-session": {alias: "locks"}, "move-pane": {alias: "movep"}, "move-window": {alias: "movew"},
		"next-layout": {alias: "nextl"}, "next-window": {alias: "next"}, "paste-buffer": {alias: "pasteb"},
		"previous-layout": {alias: "prevl"}, "previous-window": {alias: "prev"}, "refresh-client": {alias: "refresh"},
		"rename-session": {alias: "rename"}, "rename-window": {alias: "renamew"}, "resize-pane": {alias: "resizep"},
		"resize-window": {alias: "resizew"}, "rotate-window": {alias: "rotatew"}, "save-buffer": {alias: "saveb"},
		"select-layout": {alias: "selectl"}, "select-pane": {alias: "selectp"}, "select-window": {alias: "selectw"},
		"send-prefix": {}, "server-access": {}, "show-buffer": {alias: "showb"}, "show-environment": {alias: "showenv"},
		"show-hooks": {}, "show-messages": {alias: "showmsgs"}, "show-options": {alias: "show"},
		"server-info":         {alias: "info"}, // another default command-alias
		"show-prompt-history": {alias: "showphist"}, "show-window-options": {alias: "showw"}, "start-server": {alias: "start"},
		"suspend-client": {alias: "suspendc"}, "swap-pane": {alias: "swapp"}, "swap-window": {alias: "swapw"},
		"switch-client": {alias: "switchc"}, "unbind-key": {alias: "unbind"}, "unlink-window": {alias: "unlinkw"},
		"wait-for": {alias: "wait"},
	}
}

// tmuxNames resolves an exact name or alias, else every command it begins: an older tmux may have had only one.
func tmuxNames(word string) []string {
	var prefixed []string
	for _, name := range slices.Sorted(maps.Keys(tmuxCommands)) {
		if word == name || word == tmuxCommands[name].alias {
			return []string{name}
		}
		if strings.HasPrefix(name, word) {
			prefixed = append(prefixed, name)
		}
	}
	return prefixed
}

func (h handed) tmux(args []string) string {
	flags, rest, unknown := readFlags(tmuxGlobalFlags, args)
	if unknown || flags.has("C") {
		return ruleShellScript // control mode reads its commands from stdin
	}
	defer h.noStdin()()
	h.redirs = nil
	for _, line := range flags.values("c") {
		if r := h.tmuxShell(line); r != "" {
			return r
		}
	}
	if len(rest) == 0 && !flags.has("c", "V", "h") {
		return h.nothing()
	}
	return h.tmuxSequence(rest)
}

// tmuxSequence splits words at tmux's command separator, a `;` of its own or ending a word.
func (h handed) tmuxSequence(words []string) string {
	var cmd []string
	for i, w := range words {
		end := false
		switch {
		case strings.HasSuffix(w, `\;`):
			cmd = append(cmd, strings.TrimSuffix(w, `\;`)+";")
		case strings.HasSuffix(w, ";"):
			end = true
			if w != ";" {
				cmd = append(cmd, strings.TrimSuffix(w, ";"))
			}
		default:
			cmd = append(cmd, w)
		}
		if end || i == len(words)-1 {
			if r := h.tmuxCommand(cmd); r != "" {
				return r
			}
			cmd = nil
		}
	}
	return ""
}

func (h handed) tmuxCommand(words []string) string {
	h = h.deeper()
	if h.depth > maxShellDepth {
		return ruleUnparsed
	}
	if len(words) == 0 {
		return ""
	}
	if hasPlaceholder(words[0]) || strings.HasPrefix(words[0], "{") {
		return ruleShellScript
	}
	names := tmuxNames(words[0])
	if len(names) == 0 {
		return ruleShellScript // an alias the config or an earlier command defines
	}
	for _, name := range names {
		command := tmuxCommands[name]
		flags, rest, unknown := readFlags(command.flags, words[1:])
		// These two type or keep their text as it is, unless a flag says to expand it.
		if name != "send-keys" && name != "set-buffer" || flags.has("F", "X") {
			if r := h.tmuxJobs(words[1:]); r != "" {
				return r
			}
		}
		if command.judge == nil {
			continue
		}
		if unknown {
			return ruleShellScript
		}
		if r := command.judge(h, flags, rest); r != "" {
			return r
		}
	}
	return ""
}

// tmuxJobs judges each #(…), which tmux runs in a shell wherever it expands a format.
func (h handed) tmuxJobs(args []string) string {
	for _, a := range args {
		for from := strings.Index(a, "#("); from >= 0; from = strings.Index(a, "#(") {
			a = a[from+2:]
			end := jobEnd(a)
			if end < 0 {
				return ruleShellScript
			}
			if r := h.elsewhere(true, false, func() string { return h.tmuxFormatted(a[:end]) }); r != "" {
				return r
			}
		}
	}
	return ""
}

// jobEnd is the index of the parenthesis that closes a job whose body starts s, or -1.
func jobEnd(s string) int {
	open := 1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				return i
			}
		}
	}
	return -1
}

// expandFormats replaces formats and jobs with expansions, so a shell parser does not read them as comments.
func expandFormats(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '#' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch next := s[i+1]; {
		case next == '#' || next == ',' || next == '}':
			b.WriteByte(next)
			i++
		case next == '(':
			end := jobEnd(s[i+2:])
			if end < 0 {
				return "", false
			}
			b.WriteString(placeholder + splitMark)
			i += 2 + end
		case next == '{':
			open, j := 1, i+2
			for ; j < len(s) && open > 0; j++ {
				switch s[j] {
				case '{':
					open++
				case '}':
					open--
				}
			}
			if open > 0 {
				return "", false
			}
			b.WriteString(placeholder + splitMark)
			i = j - 1
		case next >= 'A' && next <= 'Z' || next >= 'a' && next <= 'z':
			b.WriteString(placeholder + splitMark)
			i++
		default:
			b.WriteByte('#')
		}
	}
	return b.String(), true
}

// opensAShell is a shell by itself, which only opens a pane to type in.
func (h handed) opensAShell(line string) bool {
	return !h.g.st.startup && !h.viaXargs && slices.Contains(shells, filepath.Base(strings.TrimSpace(line)))
}

// tmuxShell judges a line tmux hands to a shell.
func (h handed) tmuxShell(line string) string {
	if h.opensAShell(line) {
		return ""
	}
	return h.text(line)
}

func (h handed) tmuxFormatted(line string) string {
	line, ok := expandFormats(line)
	if !ok {
		return ruleShellScript
	}
	return h.tmuxShell(line)
}

// Only new-session starts in the caller's directory, and only without -c.
func (h handed) tmuxSession(flags flagValues, cmd []string) string {
	return h.tmuxPane(flags.has("c"), flags, cmd)
}

func (h handed) tmuxProgram(flags flagValues, cmd []string) string {
	return h.tmuxPane(true, flags, cmd)
}

func (h handed) tmuxPane(moved bool, flags flagValues, cmd []string) string {
	if slices.ContainsFunc(flags.values("e"), startupWord) {
		return ruleShellScript // the pane's shell, or a later one, would run that file
	}
	return h.elsewhere(moved, false, func() string {
		if len(cmd) > 1 {
			return h.argv(cmd)
		}
		if len(cmd) == 0 {
			return h.nothing()
		}
		return h.tmuxShell(cmd[0])
	})
}

func (h handed) tmuxRunShell(flags flagValues, rest []string) string {
	if len(rest) == 0 {
		return h.nothing()
	}
	if flags.has("C") {
		return h.tmuxString(rest[0])
	}
	return h.elsewhere(true, false, func() string { return h.tmuxFormatted(rest[0]) })
}

func (h handed) tmuxIfShell(flags flagValues, rest []string) string {
	if len(rest) < 2 {
		return h.nothing()
	}
	if !flags.has("F") {
		if r := h.elsewhere(true, false, func() string { return h.tmuxFormatted(rest[0]) }); r != "" {
			return r
		}
	}
	for _, command := range rest[1:] {
		if r := h.tmuxString(command); r != "" {
			return r
		}
	}
	return ""
}

func (h handed) tmuxPipePane(_ flagValues, rest []string) string {
	if len(rest) == 0 {
		return h.nothing()
	}
	return h.elsewhere(true, false, func() string { return h.tmuxFormatted(rest[0]) })
}

func (h handed) tmuxDetach(flags flagValues, _ []string) string {
	for _, line := range flags.values("E") {
		if r := h.elsewhere(true, false, func() string { return h.tmuxShell(line) }); r != "" {
			return r
		}
	}
	return ""
}

// tmuxArgument judges a tmux command given as one string or as separate words.
func (h handed) tmuxArgument(words []string) string {
	switch {
	case len(words) == 0:
		return h.nothing()
	case len(words) == 1:
		return h.tmuxString(words[0])
	case slices.ContainsFunc(words, func(w string) bool { return w == "{" || w == "}" }):
		return ruleShellScript
	}
	return h.tmuxSequence(words)
}

// tmux reads these escapes differently from a shell.
var tmuxEscape = regexp.MustCompile(`\\[0-7uUentr]`)

// tmuxString reads a command string the way a shell line splits, which tmux's own parser is close to.
func (h handed) tmuxString(s string) string {
	h = h.deeper()
	if h.depth > maxShellDepth {
		return ruleUnparsed
	}
	if r := h.tmuxJobs([]string{s}); r != "" {
		return r
	}
	text, ok := expandFormats(s)
	if !ok || tmuxEscape.MatchString(text) {
		return ruleShellScript
	}
	text = markWords.Replace(tmuxTemplateSlot.ReplaceAllLiteralString(text, placeholder))
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
	if err != nil {
		return ruleShellScript
	}
	rule := ""
	syntax.Walk(file, func(n syntax.Node) bool {
		stmt, ok := n.(*syntax.Stmt)
		if !ok || rule != "" {
			return rule == ""
		}
		switch cmd := stmt.Cmd.(type) {
		case *syntax.BinaryCmd:
		case *syntax.CallExpr:
			if slices.ContainsFunc(cmd.Assigns, func(a *syntax.Assign) bool { return a.Name != nil && startupWord(a.Name.Value) }) {
				rule = ruleShellScript
				break
			}
			words := make([]string, len(cmd.Args))
			for i, w := range cmd.Args {
				words[i] = wordText(w)
			}
			rule = h.tmuxSequence(words)
		default:
			rule = ruleShellScript // braces and the like
		}
		return rule == ""
	})
	return rule
}

// A template's %% or %1 is filled in when it runs.
var tmuxTemplateSlot = regexp.MustCompile(`%(%|[0-9])`)

func (h handed) tmuxBind(_ flagValues, rest []string) string {
	return h.tmuxArgument(rest[min(1, len(rest)):])
}

func (h handed) tmuxHook(flags flagValues, rest []string) string {
	if !flags.has("B") {
		rest = rest[min(1, len(rest)):]
	}
	return h.tmuxArgument(rest)
}

func (h handed) tmuxTemplate(_ flagValues, rest []string) string { return h.tmuxArgument(rest) }

// tmuxMenu reads name, key, command triples; an empty name is a separator and stands alone.
func (h handed) tmuxMenu(_ flagValues, rest []string) string {
	for i := 0; i < len(rest); i++ {
		if rest[i] == "" {
			continue
		}
		if i+2 >= len(rest) {
			return h.nothing()
		}
		i += 2
		if r := h.tmuxString(rest[i]); r != "" {
			return r
		}
	}
	return ""
}

var tmuxHooks = []string{"alert-activity", "alert-bell", "alert-silence", "client-active", "client-attached", "client-closed",
	"client-created", "client-detached", "client-focus-in", "client-focus-out", "client-resized", "client-session-changed",
	"client-light-theme", "client-dark-theme", "command-error", "marked-pane-changed", "pane-activity", "pane-bell",
	"pane-command-finished", "pane-command-started", "pane-created", "pane-died", "pane-exited", "pane-focus-in", "pane-focus-out",
	"pane-mode-changed", "pane-mode-entered", "pane-mode-exited", "pane-moved", "pane-prompt-closed", "pane-prompt-opened",
	"pane-resized", "pane-set-clipboard", "pane-shell-prompt", "pane-title-changed", "session-closed", "session-created",
	"session-added-to-group", "session-removed-from-group", "session-renamed", "session-window-changed", "window-closed",
	"window-created", "window-layout-changed", "window-linked", "window-pane-changed", "window-renamed", "window-resized",
	"window-unzoomed", "window-zoomed", "window-unlinked"}

// tmuxSetOption judges the options whose value tmux later runs. A name may be cut short and carry [index].
func (h handed) tmuxSetOption(_ flagValues, rest []string) string {
	if len(rest) < 2 {
		return h.nothing()
	}
	name, _, _ := strings.Cut(rest[0], "[")
	value := rest[1]
	begins := func(option string) bool { return strings.HasPrefix(option, name) }
	switch {
	case hasPlaceholder(name):
		return ruleShellScript
	case slices.ContainsFunc([]string{"default-command", "lock-command", "copy-command", "editor"}, begins):
		return h.elsewhere(true, false, func() string { return h.tmuxFormatted(value) })
	case begins("default-shell"):
		return h.elsewhere(true, false, func() string {
			if h.opensAShell(value) {
				return ""
			}
			return h.argv([]string{value})
		})
	case begins("command-alias"):
		_, command, _ := strings.Cut(value, "=")
		return h.tmuxString(command)
	case begins("default-client-command") || strings.HasPrefix(name, "after-") || slices.ContainsFunc(tmuxHooks, begins):
		return h.tmuxString(value)
	}
	return ""
}

var (
	tmuxLineBreaks = []string{"enter", "kpenter", "c-m", "c-j", "^m", "^j", "0x0d", "0x0a"}
	tmuxSpaces     = []string{"space", "0x20"}
	// Keys that move or delete, so what is typed around them does not read in order.
	tmuxEditKeys = []string{"bspace", "c-h", "dc", "delete", "up", "down", "left", "right", "home", "end", "c-a", "c-b", "c-e",
		"c-f", "c-k", "c-u", "c-w", "c-y", "c-n", "c-p", "m-b", "m-f", "m-d", "m-bspace"}
	tmuxKeyName = regexp.MustCompile(`^(([cms]-)+(\S|up|down|left|right|enter|space|tab|bspace|escape|home|end|dc|ic|npage|ppage|f\d\d?)|` +
		`\^\S|up|down|left|right|home|end|ic|insert|dc|delete|npage|pagedown|pgdn|ppage|pageup|pgup|btab|tab|escape|bspace|f\d\d?|kp([0-9]|[-+*/.]|enter))$`)
)

func (h handed) tmuxSendKeys(flags flagValues, keys []string) string {
	if len(keys) == 0 {
		return h.nothing()
	}
	if flags.has("H") {
		return ruleShellScript
	}
	if flags.has("X") {
		if len(keys) > 1 && (strings.HasPrefix(keys[0], "copy-pipe") || strings.HasPrefix(keys[0], "pipe")) {
			return h.elsewhere(true, false, func() string { return h.tmuxFormatted(keys[1]) })
		}
		return h.nothing()
	}
	// Two readings: another key name ends the line, or types nothing.
	var broken, joined strings.Builder
	write := func(s string) { broken.WriteString(s); joined.WriteString(s) }
	typed, edited := false, false
	for _, k := range keys {
		name := strings.ToLower(k)
		if flags.has("F") {
			var ok bool
			if k, ok = expandFormats(k); !ok {
				return ruleShellScript
			}
		}
		switch {
		case flags.has("l"):
		case slices.Contains(tmuxLineBreaks, name):
			write("\n")
			typed, edited = false, false
			continue
		case slices.Contains(tmuxSpaces, name):
			write(" ")
			continue
		case strings.HasPrefix(name, "0x"):
			return ruleShellScript
		case tmuxKeyName.MatchString(name):
			edited = edited || typed && slices.Contains(tmuxEditKeys, name)
			if name == "c-c" {
				write("\n")
				typed, edited = false, false
			} else {
				broken.WriteString("\n")
			}
			continue
		}
		if edited {
			return ruleShellScript
		}
		typed = true
		write(k)
	}
	return h.tmuxTyped(broken.String(), joined.String())
}

func (h handed) tmuxTyped(texts ...string) string {
	return h.elsewhere(true, false, func() string {
		for i, text := range texts {
			if strings.TrimSpace(text) == "" || i > 0 && text == texts[i-1] {
				continue
			}
			if r := h.tmuxShell(text); r != "" {
				return r
			}
		}
		return h.nothing() // xargs appends to what is typed
	})
}

func (h handed) tmuxSetBuffer(_ flagValues, rest []string) string {
	if len(rest) == 0 {
		return h.nothing()
	}
	return h.tmuxTyped(rest[0])
}

func (h handed) tmuxSetEnvironment(flags flagValues, rest []string) string {
	if len(rest) > 0 && !flags.has("u", "r") && startupWord(rest[0]) {
		return ruleShellScript
	}
	return ""
}

func (h handed) tmuxSourceFile(_ flagValues, paths []string) string {
	if slices.Contains(paths, "-") {
		return ruleShellScript
	}
	return ""
}
