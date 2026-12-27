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
	box, ok := readCopilotBox(screen)
	return strings.Join(box.rows, "\n"), ok
}

// CopilotSidebar is whether the box stands beside the open sidebar, whose footer names no mode.
func CopilotSidebar(screen string) bool {
	box, ok := readCopilotBox(screen)
	return ok && box.sidebar
}

// The fewest pane rows a box's height was measured at.
const measuredRows = 20

// CopilotBoxFull is whether the box fills all its rows, so it may show only the end of what it holds. Copilot's box
// scrolls at half the pane's rows less two, and both session hosts capture every row, the footer on the last.
func CopilotBoxFull(screen string) bool {
	box, ok := readCopilotBox(screen)
	rows := strings.Count(strings.TrimSuffix(screen, "\n"), "\n") + 1
	return ok && rows >= measuredRows && len(box.rows) == rows/2-2
}

type copilotBox struct {
	rows    []string
	sidebar bool
}

// readCopilotBox finds either drawing of the box, ─ rules around a ❯ or a ┃ side between ╻▄ and ╹▀, with one or two
// footer rows under it.
func readCopilotBox(screen string) (copilotBox, bool) {
	var lines [][]rune
	for _, line := range strings.Split(screen, "\n") {
		lines = append(lines, []rune(strings.TrimRight(line, " \r")))
	}
	for len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	for bottom := len(lines) - 2; bottom >= 0 && bottom >= len(lines)-3; bottom-- {
		var rows []string
		col, ok := edge(lines[bottom], '╹', '▀')
		if ok {
			rows, ok = blockRows(lines[:bottom], col)
		} else if col, ok = edge(lines[bottom], '─', '─'); ok {
			rows, ok = ruledRows(lines[:bottom], col)
		}
		if ok && messageFooter(lines[bottom+1:], col) && !slices.Equal(rows, []string{"Execute shell command"}) {
			return copilotBox{rows: rows, sidebar: col > 0}, true
		}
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

// messageFooter is whether the rows under the box leave it a message box. Footer words differ by approval mode, so
// only shell mode is looked for, and beside the sidebar only the focus being on the box.
func messageFooter(footer [][]rune, col int) bool {
	var under []string
	for _, line := range footer {
		under = append(under, string(line[min(col, len(line)):]))
	}
	text := strings.Join(under, "·")
	for _, part := range strings.Split(text, "·") {
		if words := strings.Fields(part); len(words) > 0 && words[0] == "Shell" {
			return false
		}
	}
	return col == 0 || strings.Contains(text, "use sidebar")
}
