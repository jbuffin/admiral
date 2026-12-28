// Package textsafe holds the rune rule for text that shows on a lock screen, in a prompt or in a prefix a reader must trust.
package textsafe

import (
	"fmt"
	"strings"
	"unicode"
)

// Hidden is true for a control, line or paragraph separator, bidi or zero-width rune: it can reorder text or fake a line break.
func Hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || (r >= '\u200B' && r <= '\u200D') || r == '\uFEFF' ||
		r == '\u2028' || r == '\u2029' || (r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// PromptLine adds one candidate note to a prompt, under its id.
func PromptLine(b *strings.Builder, id, text string) {
	// A note is one line, so no text can pose as another candidate.
	text = strings.Map(func(r rune) rune {
		if Hidden(r) {
			return ' '
		}
		return r
	}, text)
	fmt.Fprintf(b, "- %s: %s\n", id, text)
}
