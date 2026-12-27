package keymap

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	// ErrHeld is a message Admiral typed none of.
	ErrHeld = errors.New("Message held. Check the Terminal tab.")
	// ErrUnconfirmed is a message that may have reached Copilot, so nothing sends it again by itself.
	ErrUnconfirmed = errors.New("Delivery unconfirmed. Check the Terminal tab before sending again.")
)

// CopilotBox is what Copilot's message box holds on a pane's screen; ok is false for any screen without the box.
// Its dialogs, pickers and question form draw no such box, and footer words differ by approval mode, so none is matched.
func CopilotBox(screen string) (text string, ok bool) {
	lines := strings.Split(screen, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \r")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	top, bottom := -1, -1
	for i := len(lines) - 1; i >= 0 && top < 0; i-- {
		switch {
		case !rule(lines[i]):
		case bottom < 0:
			bottom = i
		default:
			top = i
		}
	}
	// The question form ends on its bottom rule; the box always has a footer under it.
	if top < 0 || bottom-top < 2 || len(lines)-bottom-1 < 1 || len(lines)-bottom-1 > 2 {
		return "", false
	}
	rows := lines[top+1 : bottom]
	first, ok := strings.CutPrefix(rows[0], "❯")
	if !ok {
		return "", false
	}
	held := []string{strings.TrimPrefix(first, " ")}
	for _, row := range rows[1:] {
		if row != "" && !strings.HasPrefix(row, "  ") {
			return "", false
		}
		held = append(held, strings.TrimPrefix(row, "  "))
	}
	return strings.Join(held, "\n"), true
}

// CopilotBoxFull is whether the box fills all its rows, so it may show only the end of what it holds. The height is
// known for a 40-row screen alone, where the one scrolled capture shows 18.
func CopilotBoxFull(screen string) bool {
	text, ok := CopilotBox(screen)
	return ok && strings.Count(text, "\n")+1 == 18 && strings.Count(strings.TrimRight(screen, "\n"), "\n")+1 == 40
}

// rule is one of the full-width lines around the box, which start in column 0.
func rule(line string) bool {
	return utf8.RuneCountInString(line) >= 10 && strings.Trim(line, "─") == ""
}
