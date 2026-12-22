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
// stdin after the words.
func stdinSlots(w string, flags []string) (slots []string, appends bool) {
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
					slots = append(slots, value(a[j+1:]))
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
			startup = startup || startupInProperty.MatchString(value)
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
		"display-popup":  {"popup", flagTable{short: "bcdehsStTwxy", bare: "BCEkN"}, handed.tmuxPopup},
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
		"send-prefix": {}, "server-access": {}, "show-buffer": {alias: "showb"},
		"show-environment": {"showenv", flagTable{short: "t", bare: "ghs"}, handed.tmuxShowEnvironment},
		"show-hooks":       {}, "show-messages": {alias: "showmsgs"}, "show-options": {alias: "show"},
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
		if r := h.elsewhere(false, false, func() string { return h.tmuxShell(line) }); r != "" {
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
	if len(names) != 1 {
		// An alias the config defines, or a prefix the guard cannot settle.
		return ruleShellScript
	}
	name := names[0]
	command := tmuxCommands[name]
	flags, rest, unknown := readFlags(command.flags, words[1:])
	// These two type or keep their text as it is, unless a flag says to expand it.
	if name != "send-keys" && name != "set-buffer" || flags.has("F", "X") {
		if r := h.tmuxJobs(words[1:]); r != "" {
			return r
		}
	}
	if h.tmuxHolds(name, words[1:]) {
		return ruleShellScript
	}
	if command.judge == nil {
		return ""
	}
	if unknown {
		return ruleShellScript
	}
	return command.judge(h, flags, rest)
}

// tmuxHolds reports that xargs puts stdin anywhere but in the name of a target or of a new session or window.
func (h handed) tmuxHolds(name string, args []string) bool {
	for i, a := range args {
		if !h.holds(a) {
			continue
		}
		named := []string{"-t", "-n"}
		if name == "new-session" {
			named = append(named, "-s")
		}
		attached := len(a) > 2 && slices.Contains(named, a[:2])
		if !attached && (i == 0 || !slices.Contains(named, args[i-1])) {
			return true
		}
	}
	return false
}

var tokenInFormat = regexp.MustCompile(`\b(` + strings.Join(tokenNames, "|") + `)\b`)

// namesToken reports a variable's name that is a token's, or that is not shown.
func namesToken(name string) bool { return hasPlaceholder(name) || slices.Contains(tokenNames, name) }

// formatNamesToken reports a token's name inside a #{…}, which tmux fills from its environment.
func formatNamesToken(s string) bool {
	for from := strings.Index(s, "#{"); from >= 0; from = strings.Index(s, "#{") {
		s = s[from+2:]
		end, open := 0, 1
		for ; end < len(s) && open > 0; end++ {
			switch s[end] {
			case '{':
				open++
			case '}':
				open--
			}
		}
		if tokenInFormat.MatchString(s[:end]) {
			return true
		}
	}
	return false
}

func (h handed) tmuxShowEnvironment(_ flagValues, rest []string) string {
	if len(rest) == 0 || namesToken(rest[0]) {
		return ruleTokenRead
	}
	return ""
}

var plainTime = regexp.MustCompile(`%[YmdHMSFTyj%]`)

// strftimeAdds reports a conversion, in a line tmux puts through strftime, that may add a separator.
func strftimeAdds(line string) bool {
	return strings.Contains(plainTime.ReplaceAllString(line, ""), "%")
}

// tmuxJobs judges each #(…), which tmux runs in a shell wherever it expands a format.
func (h handed) tmuxJobs(args []string) string {
	for _, a := range args {
		if formatNamesToken(a) {
			return ruleTokenRead
		}
		for from := strings.Index(a, "#("); from >= 0; from = strings.Index(a, "#(") {
			a = a[from+2:]
			end := jobEnd(a)
			if end < 0 {
				return ruleShellScript
			}
			if r := h.elsewhere(true, false, func() string { return h.tmuxFormatted(a[:end]) }); r != "" {
				return r
			}
			if strftimeAdds(a[:end]) {
				return ruleShellScript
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

// unsafeMark follows a format whose value the line does not bound: tmux fills it in before the shell
// parses, so it can add a command.
const unsafeMark = "\x02"

// Formats whose values are ids, numbers or flags.
var boundedFormats = []string{"pane_id", "window_id", "session_id", "pane_index", "window_index", "pane_pid", "pane_width",
	"pane_height", "pane_left", "pane_top", "pane_right", "pane_bottom", "pane_active", "window_active", "window_width",
	"window_height", "window_panes", "session_windows", "history_size", "cursor_x", "cursor_y", "client_width", "client_height"}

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
			b.WriteString(placeholder + splitMark + unsafeMark)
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
			if !slices.Contains(boundedFormats, s[i+2:j-1]) {
				b.WriteString(unsafeMark)
			}
			i = j - 1
		case next >= 'A' && next <= 'Z' || next >= 'a' && next <= 'z':
			b.WriteString(placeholder + splitMark)
			if !strings.ContainsRune("DIP", rune(next)) {
				b.WriteString(unsafeMark)
			}
			i++
		default:
			b.WriteByte('#')
		}
	}
	return b.String(), true
}

var oneWord = regexp.MustCompile(`^[\w./+-]+$`)

// opensAShell is a shell by itself, which only opens a pane to type in.
func (h handed) opensAShell(line string) bool {
	line = strings.TrimSpace(line)
	return !h.g.st.startup && !h.appended() && !h.holds(line) && oneWord.MatchString(line) && slices.Contains(shells, filepath.Base(line))
}

// tmuxShell judges a line tmux hands to a shell.
func (h handed) tmuxShell(line string) string {
	if h.opensAShell(line) {
		return ""
	}
	return h.text(line)
}

// tmuxFormatted judges a shell line that tmux fills formats into first.
func (h handed) tmuxFormatted(line string) string {
	line, ok := expandFormats(line)
	if !ok {
		return ruleShellScript
	}
	if r := h.tmuxShell(line); r != "" {
		return r
	}
	if strings.Contains(line, unsafeMark) {
		return ruleShellScript
	}
	return ""
}

// filled refuses a format in a line that an older or newer tmux may fill before running it.
func (h handed) filled(line string) string {
	if expanded, ok := expandFormats(line); !ok || strings.Contains(expanded, unsafeMark) {
		return ruleShellScript
	}
	return ""
}

func (h handed) tmuxPopup(flags flagValues, cmd []string) string {
	if r := h.tmuxProgram(flags, cmd); r != "" || len(cmd) != 1 {
		return r
	}
	return h.filled(cmd[0])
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
	if r := h.elsewhere(true, false, func() string { return h.tmuxFormatted(rest[0]) }); r != "" {
		return r
	}
	if strftimeAdds(rest[0]) {
		return ruleShellScript
	}
	return ""
}

func (h handed) tmuxDetach(flags flagValues, _ []string) string {
	for _, line := range flags.values("E") {
		if r := h.elsewhere(true, false, func() string { return h.tmuxShell(line) }); r != "" {
			return r
		}
		if r := h.filled(line); r != "" {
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
	rule, mixed := "", false // mixed: shell syntax that tmux does not have
	syntax.Walk(file, func(n syntax.Node) bool {
		stmt, ok := n.(*syntax.Stmt)
		if !ok || rule != "" {
			return rule == ""
		}
		mixed = mixed || len(stmt.Redirs) > 0 || stmt.Negated || stmt.Background || stmt.Coprocess
		switch cmd := stmt.Cmd.(type) {
		case *syntax.BinaryCmd:
			mixed = true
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
	if rule == "" && mixed {
		return ruleShellScript
	}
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
	case hasPlaceholder(name), strings.Contains(name, "#{"), strings.Contains(name, "#("):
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
	tmuxTabKeys    = []string{"tab", "c-i", "^i", "btab", "0x09", "0x9"}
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
		if strings.HasPrefix(keys[0], "copy-pipe") || strings.HasPrefix(keys[0], "pipe") {
			_, rest, unknown := readFlags(flagTable{bare: "CPa"}, keys[1:])
			if unknown {
				return ruleShellScript
			}
			if len(rest) > 0 {
				return h.elsewhere(true, false, func() string { return h.tmuxFormatted(rest[0]) })
			}
		}
		return h.nothing()
	}
	if slices.ContainsFunc(keys, h.holds) {
		return ruleShellScript
	}
	// Two readings: another key name ends the line, or types nothing.
	var broken, joined strings.Builder
	write := func(s string) { broken.WriteString(s); joined.WriteString(s) }
	typed, edited, completing := false, false, false
	for _, k := range keys {
		if completing {
			return ruleShellScript // Tab completed text the guard cannot see
		}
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
		case typed && slices.Contains(tmuxTabKeys, name):
			completing = true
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
		tabbed := k
		if !typed {
			tabbed = strings.TrimLeft(k, " \t") // a Tab with nothing typed completes nothing
		}
		if before, after, tab := strings.Cut(tabbed, "\t"); tab && (typed || strings.TrimSpace(before) != "") {
			if after != "" {
				return ruleShellScript
			}
			completing = true
		}
		typed = true
		write(k)
	}
	return h.tmuxTyped(broken.String(), joined.String())
}

// asTyped is text as an interactive zsh reads it, where # does not start a comment.
func asTyped(text string) string {
	for from := strings.Index(text, "#("); from >= 0; from = strings.Index(text, "#(") {
		end := jobEnd(text[from+2:])
		if end < 0 {
			break
		}
		text = text[:from] + "x" + text[from+2+end+1:]
	}
	return strings.ReplaceAll(text, "#", "x")
}

func (h handed) tmuxTyped(texts ...string) string {
	for _, text := range texts {
		if strings.Contains(text, "#") {
			texts = append(texts, asTyped(text))
		}
	}
	return h.elsewhere(true, false, func() string {
		for i, text := range texts {
			if strings.TrimSpace(text) == "" || i > 0 && text == texts[i-1] {
				continue
			}
			if r := h.tmuxShell(text); r != "" {
				return r
			}
			if strings.Contains(text, unsafeMark) {
				return ruleShellScript // a format filled in before it is typed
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
