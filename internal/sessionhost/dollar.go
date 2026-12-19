package sessionhost

import (
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// tmux before 3.5 prints a backslash before a $ that starts a name (letter, underscore or brace) in the output of any
// command (utf8_strvis in utf8.c, reached through server_client_print); 3.5 limits that to double-quoted output.
// A backslash of the value itself is printed as it is, so removing one backslash before each such $ undoes it.
func unescapeDollars(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+2 < len(s) && s[i+1] == '$' && startsName(s[i+2]) {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func startsName(c byte) bool {
	return c == '_' || c == '{' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// dollarEscapedBy reads the answer of `tmux -V`; a version it cannot read is taken as new.
func dollarEscapedBy(version string) bool {
	v := strings.TrimPrefix(strings.TrimSpace(version), "tmux ")
	major, rest, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	digits := rest
	for i, c := range rest {
		if c < '0' || c > '9' {
			digits = rest[:i]
			break
		}
	}
	maj, err1 := strconv.Atoi(major)
	min, err2 := strconv.Atoi(digits)
	return err1 == nil && err2 == nil && (maj < 3 || maj == 3 && min < 5)
}

var dollarEscapes sync.Map // tmux path -> bool

// readBack is a command's output as the value stored: it undoes the escaping of the tmux at path, if it does that.
func readBack(tmux, out string) string {
	if !strings.Contains(out, "$") {
		return out
	}
	known, ok := dollarEscapes.Load(tmux)
	if !ok {
		v, err := exec.Command(tmux, "-V").Output()
		if err != nil {
			return out // not cached: the next read asks again
		}
		known, _ = dollarEscapes.LoadOrStore(tmux, dollarEscapedBy(string(v)))
	}
	if known.(bool) {
		return unescapeDollars(out)
	}
	return out
}
