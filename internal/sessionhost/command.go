package sessionhost

import (
	"strings"
	"unicode"
)

// CommandLine is argv as one start command, each argument still its own to anything that splits it as a shell does.
func CommandLine(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = commandWord(a)
	}
	return strings.Join(words, " ")
}

// commandWord never leaves a backslash bare or escapes with one: a Windows reader takes it as part of a path.
func commandWord(a string) string {
	bare := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=@%+,", r)
	}
	if a != "" && strings.IndexFunc(a, func(r rune) bool { return !bare(r) }) < 0 {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'"'"'`) + "'"
}

// PastedText is text as a paste carries it: no control character but newline and tab, so none ends the paste early,
// and each newline a carriage return unless keepLF.
func PastedText(text string, keepLF bool) string {
	// A lone carriage return is a line break, not a control to drop.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	if !keepLF {
		text = strings.ReplaceAll(text, "\n", "\r")
	}
	return text
}
