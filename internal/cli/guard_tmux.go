// How the guard reads tmux's command names, strings and formats. It runs no tmux.
package cli

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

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
		if tokenInFormat.MatchString(varName(hostGOOS, s[:end])) {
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
	return !h.g.st.startup && !h.appended() && !h.holds(line) && oneWord.MatchString(line) && slices.Contains(shells, programName(hostGOOS, line))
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
