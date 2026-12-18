package transcriptfs

import (
	"regexp"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// splitStart splits a pane's start command into its arguments the way a shell would: tmux shows the argv
// single-quoted when it started one, and plain when it started a string.
func splitStart(cmd string) []string {
	var (
		args  []string
		cur   strings.Builder
		in    bool // a word is open, even an empty quoted one
		quote rune
	)
	flush := func() {
		if in {
			args = append(args, cur.String())
			cur.Reset()
			in = false
		}
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case quote == '"':
			switch {
			case c == '"':
				quote = 0
			case c == '\\' && i+1 < len(rs) && strings.ContainsRune(`"\$`+"`", rs[i+1]):
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, in = c, true
		case c == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			in = true
		case c == ' ' || c == '\t' || c == '\n':
			flush()
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	flush()
	return args
}

// Flags whose next argument is an order's text, so it is not read as one of ours.
var takesOrder = map[string]bool{"-i": true, "--interactive": true, "-p": true, "--prompt": true}

// StartFlag finds a flag Admiral put in the start command: before the first "--", and never inside an order's text.
func StartFlag(cmd, name string) (value string, present bool) {
	args := splitStart(cmd)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if takesOrder[a] {
			i++
			continue
		}
		if a == name {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v, true
		}
	}
	return "", false
}

var sessionUUID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// startedThread is the thread a Codex launch resumed: "resume <id>" right after the executable that codex-pane runs.
func startedThread(cmd string) (string, bool) {
	args := splitStart(cmd)
	pane := slices.Index(args, "codex-pane")
	if pane < 0 {
		return "", false
	}
	args = args[pane+1:]
	end := slices.Index(args, "--")
	if end < 0 || end+2 > len(args) {
		return "", false
	}
	args = args[end+2:] // past codex-pane's "--" and the executable
	for len(args) > 0 {
		if args[0] == "--no-daemon" {
			args = args[1:]
		} else if args[0] == "--remote" && len(args) > 1 {
			args = args[2:]
		} else {
			break
		}
	}
	if len(args) < 2 || args[0] != "resume" || !IsSessionID(args[1]) {
		return "", false
	}
	return args[1], true
}

// LaunchRecord reads a Claude or Copilot pane's transcript option, "<unix ns> launch <path>". The option is writable
// from the pane and the start command is not, so the id the launch gave the harness decides.
func LaunchRecord(harness, raw, startCmd string) (path, id string, ok bool) {
	parts := strings.SplitN(raw, " ", 3)
	if len(parts) != 3 || parts[1] != "launch" || !sessionhost.ValidTranscriptPath(parts[2]) {
		return "", "", false
	}
	id, valid := SessionIDFor(harness, parts[2])
	if started, found := StartedSession(harness, startCmd); !valid || !found || started != id {
		return "", "", false
	}
	return parts[2], id, true
}

// StartedSession is the session id the launch gave the harness, read from the start command the pane cannot rewrite.
// A resumed ship keeps its conversation id; a new Codex ship is given none.
func StartedSession(harness, startCmd string) (id string, ok bool) {
	if harness == "codex" {
		return startedThread(startCmd)
	}
	flags := []string{"--session-id"}
	if harness == "claude" || harness == "copilot" {
		flags = append(flags, "--resume")
	}
	for _, f := range flags {
		if v, present := StartFlag(startCmd, f); present && sessionUUID.MatchString(v) {
			return v, true
		}
	}
	return "", false
}
