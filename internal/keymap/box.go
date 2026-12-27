package keymap

import (
	"errors"
	"slices"
	"strings"
)

var (
	// ErrHeld is a message Admiral typed none of.
	ErrHeld = errors.New("Message held. Check the Terminal tab.")
	// ErrUnconfirmed is a message that may have reached Copilot, so nothing sends it again by itself.
	ErrUnconfirmed = errors.New("Delivery unconfirmed. Check the Terminal tab before sending again.")
)

// CopilotBox is what Copilot's message box holds on a pane's screen; ok is false for any screen without the box.
// Its dialogs, pickers and question form draw no such box. Shell mode draws the same one, and is no message box.
func CopilotBox(screen string) (text string, ok bool) {
	box, ok := readCopilotBox(screen, false)
	return strings.Join(box.rows, "\n"), ok
}

// CopilotBoxEmptied is whether the box holds nothing after an Enter, when who has the keys no longer matters.
func CopilotBoxEmptied(screen string) bool {
	box, ok := readCopilotBox(screen, true)
	return ok && strings.Join(box.rows, "\n") == ""
}

// CopilotModeHidden is whether the screen has a box it doesn't name the mode of: one beside the sidebar, or one drawn
// without ❯, over a footer that says no mode.
func CopilotModeHidden(screen string) bool {
	box, ok := readCopilotBox(screen, false)
	return ok && box.modeHidden
}

// The fewest pane rows a box's height was measured at.
const measuredRows = 20

// CopilotBoxFull is whether the box fills all its rows, so it may show only the end of what it holds. Copilot's box
// scrolls at half the pane's rows less two, and both session hosts capture every row, the footer on the last.
func CopilotBoxFull(screen string) bool {
	box, ok := readCopilotBox(screen, false)
	rows := strings.Count(strings.TrimSuffix(screen, "\n"), "\n") + 1
	return ok && rows >= measuredRows && len(box.rows) == rows/2-2
}

type copilotBox struct {
	rows       []string
	modeHidden bool
}

// readCopilotBox finds either drawing of the box, ─ rules around a ❯ or a ┃ side between ╻▄ and ╹▀, with one or two
// footer rows under it.
func readCopilotBox(screen string, entered bool) (copilotBox, bool) {
	var lines [][]rune
	for _, line := range strings.Split(screen, "\n") {
		lines = append(lines, []rune(strings.TrimRight(line, " \r")))
	}
	for len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	for bottom := len(lines) - 2; bottom >= 0 && bottom >= len(lines)-3; bottom-- {
		var rows []string
		col, block := edge(lines[bottom], '╹', '▀')
		ok := block
		if block {
			rows, ok = blockRows(lines[:bottom], col)
		} else if col, ok = edge(lines[bottom], '─', '─'); ok {
			rows, ok = ruledRows(lines[:bottom], col)
		}
		if !ok || slices.Equal(rows, []string{"Execute shell command"}) {
			continue
		}
		words, footer := readFooter(lines[bottom+1:], col)
		// Footer words differ by approval mode, so only shell mode is refused by name.
		if slices.Contains(words, "Shell") {
			continue
		}
		named := slices.ContainsFunc(words, func(w string) bool { return slices.Contains(messageModes, w) })
		// Beside the sidebar a footer that names no mode takes an empty box alone: before Enter, one with the focus
		// and no work, which could be hiding shell mode.
		empty := strings.Join(rows, "\n") == ""
		if col > 0 && !named && !(empty && (entered || strings.Contains(footer, "use sidebar") && !working(footer))) {
			continue
		}
		// Without the sidebar ❯ marks the mode in the ruled drawing; the block one only names it in the footer.
		return copilotBox{rows: rows, modeHidden: (col > 0 || block) && !named}, true
	}
	return copilotBox{}, false
}

// edge is a line that closes the box: corner then fill to its end, from column 0 or straight after the sidebar's │.
func edge(line []rune, corner, fill rune) (col int, ok bool) {
	col = slices.Index(line, corner)
	if col < 0 || !besideBorder(line, col) || len(line)-col < 10 {
		return 0, false
	}
	return col, strings.Trim(string(line[col+1:]), string(fill)) == ""
}

func besideBorder(line []rune, col int) bool {
	return col == 0 || col <= len(line) && line[col-1] == '│'
}

func blockRows(above [][]rune, col int) (rows []string, ok bool) {
	for i := len(above) - 1; i >= 0; i-- {
		if top, found := edge(above[i], '╻', '▄'); found && top == col {
			return rows, len(rows) > 0
		}
		line := above[i]
		if len(line) <= col || line[col] != '┃' || !besideBorder(line, col) {
			break
		}
		text := string(line[col+1:])
		if text != "" && !strings.HasPrefix(text, " ") {
			break
		}
		rows = slices.Insert(rows, 0, strings.TrimPrefix(text, " "))
	}
	return nil, false
}

func ruledRows(above [][]rune, col int) (rows []string, ok bool) {
	top := len(above) - 1
	for ; top >= 0; top-- {
		if at, found := edge(above[top], '─', '─'); found && at == col {
			break
		}
	}
	if top < 0 || top == len(above)-1 {
		return nil, false
	}
	for i, line := range above[top+1:] {
		if !besideBorder(line, col) {
			return nil, false
		}
		text := string(line[min(col, len(line)):])
		prefix := "  "
		if i == 0 {
			prefix = "❯"
		}
		rest, found := strings.CutPrefix(text, prefix)
		if !found && (i == 0 || text != "") {
			return nil, false
		}
		if i == 0 {
			rest = strings.TrimPrefix(rest, " ")
		}
		rows = append(rows, rest)
	}
	return rows, true
}

// The footer's names for the modes where Enter sends a message.
var messageModes = []string{"Interactive", "Plan", "Autopilot"}

// readFooter is the rows under the box right of the sidebar, and the first word of each of their parts.
func readFooter(lines [][]rune, col int) (words []string, footer string) {
	var under []string
	for _, line := range lines {
		under = append(under, string(line[min(col, len(line)):]))
	}
	footer = strings.Join(under, "·")
	for _, part := range strings.Split(footer, "·") {
		if fields := strings.Fields(part); len(fields) > 0 {
			words = append(words, fields[0])
		}
	}
	return words, footer
}

// working is whether the footer shows a turn under way, by its status mark or its interrupt key.
func working(footer string) bool {
	return strings.ContainsAny(footer, "○◎●") || strings.Contains(footer, "interrupt")
}
