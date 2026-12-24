// Runners are programs handed a command to run: systemd-run, launchctl, tmux, script and parallel. The guard
// judges that command with its ordinary rules, and refuses it where it cannot read it.
package cli

import (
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
		"flock":       handed.flock,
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
	if len(words) > 0 && h.holds(words[0]) {
		return ruleShellScript // stdin names the program
	}
	if len(words) == 0 {
		return h.nothing()
	}
	return h.g.runWords(h.c, words, h.redirs, h.line, h.depth, h.viaXargs)
}

// text judges a line that a shell reads.
func (h handed) text(text string) string {
	if h.holds(text) {
		return ruleShellScript
	}
	if strings.TrimSpace(text) != "" {
		if r := h.g.script(h.c, text, h.line, h.depth); r != "" {
			return r
		}
	}
	return h.nothing() // xargs may put stdin into the line
}

// appended reports that xargs adds its stdin after the words.
func (h handed) appended() bool { return h.viaXargs && h.g.st.appends }

// holds reports that xargs puts stdin into s.
func (h handed) holds(s string) bool {
	return h.viaXargs && slices.ContainsFunc(h.g.st.repl, func(r string) bool { return strings.Contains(s, r) })
}

// nothing is a runner with no command of its own: when xargs appends, stdin supplies one.
func (h handed) nothing() string {
	if h.appended() {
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
	was, fed := h.g.st.stdinOK, h.g.st.fed
	h.g.st.stdinOK, h.g.st.fed = false, false
	return func() { h.g.st.stdinOK, h.g.st.fed = was, fed }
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

const maxReadings = 16

// The value a flag takes when the next word is not its own.
var unsetValues = map[string]string{"i": "{}", "replace": "{}", "e": "_", "eof": "_", "max-lines": "1"}

var wholeReplacement = regexp.MustCompile(`^\{[^{}]*\}$`)

var xargsFlags = flagTable{short: "ILnPsdEaJRS", bare: "0oprtx",
	long:     []string{"max-args", "max-procs", "max-chars", "delimiter", "arg-file"},
	longBare: []string{"null", "open-tty", "interactive", "verbose", "exit", "no-run-if-empty", "show-limits", "help", "version"},
	optional: map[string]func(string) bool{"replace": notAFlag, "eof": notAFlag, "max-lines": notAFlag},
}

// wrapperReadings lists the ways to read a wrapper whose flag may or may not take the next word: versions
// differ, so each is judged. Every reading but a lone one writes that value into its flag's word.
func wrapperReadings(w string, args []string) ([][]string, bool) {
	switch w {
	case "parallel":
		return optionalReadings(parallelFlags, args)
	case "xargs":
		return optionalReadings(xargsFlags, args)
	}
	return nil, true
}

func optionalReadings(t flagTable, args []string) ([][]string, bool) {
	for i := 0; i+1 < len(args); i++ {
		a, next := args[i], args[i+1]
		if a == "--" || len(a) < 2 || a[0] != '-' {
			break
		}
		name, last, takes := flagTakesNext(t, a, next)
		if !takes {
			continue
		}
		unset, unsure := unsetValues[name]
		// parallel's own {} is its replacement string, unless a later -- shows the flag takes no value.
		own := t.optional["i"] != nil && wholeReplacement.MatchString(next) && !slices.Contains(args, "--")
		if !unsure || !last || next == "" || !notAFlag(next) || own {
			i++
			continue
		}
		eq := ""
		if a[1] == '-' {
			eq = "="
		}
		var all [][]string
		for _, reading := range [][]string{
			slices.Concat(args[:i], []string{a + eq + next}, args[i+2:]),
			slices.Concat(args[:i], []string{a + eq + unset}, args[i+1:]),
		} {
			found, ok := optionalReadings(t, reading)
			if all = append(all, found...); !ok || len(all) > maxReadings {
				return nil, false
			}
		}
		return all, true
	}
	return [][]string{args}, true
}

// flagTakesNext reports whether next is the value of the flag, or cluster, a; last that its flag ends the word.
func flagTakesNext(t flagTable, a, next string) (name string, last, takes bool) {
	if a[1] == '-' {
		name = a[2:]
		if fits := t.optional[name]; fits != nil {
			return name, true, fits(next)
		}
		return name, true, slices.Contains(t.long, name)
	}
	for j := 1; j < len(a); j++ {
		name, last = a[j:j+1], j == len(a)-1
		if fits := t.optional[name]; fits != nil {
			return name, last, last && fits(next)
		}
		if strings.Contains(t.short, name) {
			return name, last, last
		}
	}
	return "", false, false
}

// stdinSlots is the replace strings of an xargs or parallel with these flags, and whether it also adds
// stdin after the words of cmd.
func stdinSlots(w string, flags, cmd []string) (slots []string, appends bool) {
	if w != "xargs" {
		return nil, true
	}
	for i := 0; i < len(flags); i++ {
		a := flags[i]
		value := func(inline string) string {
			if inline == "" && i+1 < len(flags) {
				i++
				return flags[i]
			}
			return inline
		}
		switch {
		case a == "--":
			i = len(flags)
		case strings.HasPrefix(a, "--"):
			name, v, _ := strings.Cut(a[2:], "=")
			switch name {
			case "replace":
				if v == "" {
					v = "{}"
				}
				slots = append(slots, v)
			case "max-args", "max-lines":
				appends = true
			}
		case len(a) > 1 && a[0] == '-':
		cluster:
			for j := 1; j < len(a); j++ {
				switch c := a[j]; {
				case c == 'I' || c == 'J':
					v := value(a[j+1:])
					slots = append(slots, v)
					// -J replaces only a whole word, and two expansions can't be told apart.
					appends = appends || c == 'J' && (hasPlaceholder(v) || !slices.Contains(cmd, v))
					break cluster
				case c == 'i':
					v := a[j+1:]
					if v == "" {
						v = "{}"
					}
					slots = append(slots, v)
					break cluster
				case strings.IndexByte(xargsFlags.short, c) >= 0 || c == 'l':
					appends = appends || c == 'n' || c == 'L' || c == 'l'
					if c != 'l' {
						value(a[j+1:])
					}
					break cluster
				}
			}
		}
	}
	slots = slices.DeleteFunc(slots, func(s string) bool { return s == "" })
	return slots, appends || len(slots) == 0
}

// startupWord reports NAME or NAME=value that sets a shell's startup file, or whose name is not shown.
func startupWord(word string) bool {
	name, _, _ := strings.Cut(word, "=")
	return hasPlaceholder(name) || slices.Contains(startupNames, varName(hostGOOS, name))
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
	if slices.ContainsFunc(flags.values("E", "setenv", "p", "property", "timer-property", "path-property", "socket-property"), h.holds) {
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
			startup = startup || startupInProperty.MatchString(varName(hostGOOS, value))
		}
	}
	expand := flags.values("expand-environment") // the last one wins
	expands := len(expand) == 0 || !slices.Contains([]string{"no", "false", "0", "off", "n", "f"}, strings.ToLower(expand[len(expand)-1]))
	sameDir := flags.has("scope", "same-dir", "d") && !chdir
	r := h.elsewhere(!sameDir, startup, func() string { return h.argv(cmd) })
	if r == "" && expands && slices.ContainsFunc(cmd, func(w string) bool { return strings.Contains(w, "$") }) {
		return ruleShellScript // systemd expands it after the guard has read it
	}
	return r
}

var launchctlSubmitFlags = flagTable{short: "lpoe"}

var launchctlCommands = strings.Fields(`asuser attach blame bootout bootstrap bsexec config debug disable dumpstate
	enable error examine export getenv help hostinfo kickstart kill limit list load managername manageruid managerpid
	plist print print-cache print-disabled procinfo reboot remove resolveport runstats setenv start stop submit
	uncache unload unsetenv userswitch variant version`)

func (h handed) launchctl(args []string) string {
	if len(args) == 0 {
		return h.nothing()
	}
	var cmd []string
	switch sub := args[0]; {
	case hasPlaceholder(sub), h.viaXargs && (h.holds(sub) || !slices.Contains(launchctlCommands, sub)):
		return ruleShellScript
	case sub == "export":
		return ruleTokenRead // it prints the whole environment
	case sub == "getenv":
		if len(args) < 2 {
			return h.nothing()
		}
		if namesToken(args[1]) || h.holds(args[1]) {
			return ruleTokenRead
		}
		return ""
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
	text := func(line string) string { return h.elsewhere(false, false, func() string { return h.text(line) }) }
	// util-linux takes -c anywhere before --.
	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	} else if r := text(strings.Join(args[end+1:], " ")); r != "" {
		return r
	}
	linux := scriptReadings[len(scriptReadings)-1]
	_, after, _ := readFlags(linux, args)
	lead := len(args) - len(after)
	for i, a := range args[:end] {
		// util-linux accepts a long flag cut short.
		name, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !strings.HasPrefix(a, "--") || name == "" || name == "command" {
			continue
		}
		if strings.HasPrefix("command", name) || i < lead && !slices.Contains(linux.long, name) && !slices.Contains(linux.longBare, name) {
			return ruleShellScript
		}
	}
	command := false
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
			command = true
			if r := text(line); r != "" {
				return r
			}
		}
	}
	bare, playback := false, false
	for _, table := range scriptReadings {
		flags, rest, _ := readFlags(table, args)
		playback = playback || flags.has("p")
		if slices.ContainsFunc(args[:len(args)-len(rest)+min(1, len(rest))], h.holds) {
			return ruleShellScript // stdin could be a flag, or the file
		}
		read := args[:len(args)-len(rest)]
		if len(read) == 0 || read[len(read)-1] != "--" {
			rest = rest[min(1, len(rest)):] // the file
			if len(rest) > 0 && rest[0] == "--" {
				rest = rest[1:]
			}
		}
		bare = bare || len(rest) == 0
		if r := h.argv(rest); r != "" {
			return r
		}
	}
	// With no command it runs a shell, which reads what the line feeds it.
	if bare && !command && !playback && h.g.st.fed {
		return h.g.shell(h.c, nil, h.redirs, h.line, h.depth)
	}
	return ""
}

var flockFlags = flagTable{short: "wEc", bare: "sxunoFehV",
	long: []string{"timeout", "wait", "conflict-exit-code", "start", "length", "fd", "command"},
	longBare: []string{"shared", "exclusive", "unlock", "nonblock", "nb", "nonblocking", "close", "no-fork", "fcntl", "verbose",
		"help", "version"},
}

// flockOldReading is flock without -c among its flags, as the guard first read it.
func flockOldReading(args []string) []string {
	rest, _ := skipWrapperFlags("", wrapper{"wE", []string{"timeout", "conflict-exit-code"}, 1, ""}, args)
	return rest
}

func (h handed) flock(args []string) string {
	_, after, _ := readFlags(flockFlags, args)
	for _, a := range args[:len(args)-len(after)] {
		name, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if strings.HasPrefix(a, "--") && name != "" && !slices.Contains(flockFlags.long, name) && !slices.Contains(flockFlags.longBare, name) {
			return ruleShellScript // cut short, or one the guard does not know
		}
	}
	rest, script := skipWrapperFlags("flock", wrappers["flock"], args)
	// stdin in the lock file, or before it, could be -c and a command; judge what follows first.
	slotted := slices.ContainsFunc(args[:len(args)-len(rest)], h.holds)
	if script != "" {
		if r := h.elsewhere(false, false, func() string { return h.text(script) }); r != "" {
			return r
		}
	}
	if len(rest) > 0 && len(rest[0]) > 2 && strings.HasPrefix(rest[0], "--") {
		return ruleShellScript // -c cut short, after the file
	}
	if slices.ContainsFunc(args[:len(args)-len(rest)], startupAssign) {
		h.g.st.startup = true
	}
	if old := flockOldReading(args); len(old) > 0 && !slices.Equal(old, rest) {
		if r := h.argv(old); r != "" {
			return r
		}
	}
	r := ""
	if len(rest) > 0 || script == "" {
		r = h.argv(rest)
	}
	if r == "" && slotted {
		return ruleShellScript
	}
	return r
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
	if slices.ContainsFunc(args[:len(args)-len(inputs)], h.holds) {
		return ruleShellScript
	}
	if r := h.parallelFlagCommands(flags); r != "" {
		return r
	}
	startup := slices.ContainsFunc(flags.values("env"), startupWord)
	moved := flags.has("workdir", "work-dir", "wd", "S", "sshlogin", "sshloginfile", "slf")
	r := h.elsewhere(moved, startup, func() string {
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
	if r == "" && slices.ContainsFunc(args, func(w string) bool { return strings.Contains(w, "{=") }) {
		return ruleShellScript // {= =} is Perl
	}
	return r
}

var plainColumn = regexp.MustCompile(`^\w*$`)

// parallelFlagCommands judges the flags whose value parallel runs.
func (h handed) parallelFlagCommands(flags flagValues) string {
	if flags.has("rpl", "parens", "filter", "group-by", "groupby") ||
		slices.ContainsFunc(flags.values("shard", "bin"), func(v string) bool { return !plainColumn.MatchString(v) }) {
		return ruleShellScript // they take Perl
	}
	lines := flags.values("limit", "ssh", "compress-program", "decompress-program", "use-compress-program", "use-decompress-program")
	// A server may be given as its own ssh command, after a count of jobs.
	for _, v := range flags.values("S", "sshlogin") {
		for _, server := range strings.Split(v, ",") {
			if server = jobCount.ReplaceAllString(server, ""); !onlyExpansion(server) {
				lines = append(lines, server)
			}
		}
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if r := h.elsewhere(true, false, func() string { return h.g.script(h.c, line, h.line, h.depth) }); r != "" {
			return r
		}
	}
	return ""
}

var jobCount = regexp.MustCompile(`^\d+/`)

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

// namesToken reports a variable's name that is a token's, or that is not shown.
func namesToken(name string) bool {
	return hasPlaceholder(name) || slices.Contains(tokenNames, varName(hostGOOS, name))
}
