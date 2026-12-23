package permlog

import (
	"slices"
	"strings"
)

// powershellScript is the script of a command that runs one PowerShell script and nothing else, and ok is false for
// any other, so the log never shows part of a command as the whole.
func powershellScript(command string) (script string, ok bool) {
	argv, ok := splitCodexCommand(command)
	if !ok || len(argv) < 3 {
		return "", false
	}
	program := strings.ToLower(argv[0][strings.LastIndexAny(argv[0], `/\`)+1:])
	if !slices.Contains([]string{"pwsh", "powershell"}, strings.TrimSuffix(program, ".exe")) {
		return "", false
	}
	for _, flag := range argv[1 : len(argv)-2] {
		if !strings.EqualFold(flag, "-NoProfile") && !strings.EqualFold(flag, "-NoLogo") {
			return "", false
		}
	}
	script = argv[len(argv)-1]
	return script, strings.EqualFold(argv[len(argv)-2], "-Command") && script != ""
}

// splitCodexCommand reverses the quoting of the Rust shlex crate, which Codex joins an argv with, and refuses a string
// that crate could not have written.
func splitCodexCommand(s string) ([]string, bool) {
	var argv []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == ' ' && inWord:
			argv = append(argv, word.String())
			word.Reset()
			inWord = false
			continue
		case c == '\'':
			n := strings.IndexByte(s[i+1:], '\'')
			if n < 0 {
				return nil, false
			}
			word.WriteString(s[i+1 : i+1+n])
			i += n + 1
		case c == '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					if i++; i == len(s) || !strings.ContainsRune("\\\"$`", rune(s[i])) {
						return nil, false
					}
				}
				word.WriteByte(s[i])
			}
			if i == len(s) {
				return nil, false
			}
		case strings.ContainsRune("+-./:@]_", rune(c)) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9':
			word.WriteByte(c)
		default:
			return nil, false
		}
		inWord = true
	}
	return append(argv, word.String()), inWord
}
