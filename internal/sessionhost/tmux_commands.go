package sessionhost

import (
	"fmt"
	"strings"
)

// Control mode reads each line with tmux's own parser, so an argument that might carry a
// quote, a backslash or a $ goes through quoteArg.

const modeFormat = "#{cursor_x}|#{cursor_y}|#{cursor_flag}|#{keypad_cursor_flag}|#{alternate_on}|#{bracket_paste_flag}|#{mouse_any_flag}|#{window_width}|#{window_height}|#{history_size}"

// A $ is closed out of the double quotes and single-quoted: tmux expands a bare $ outside single quotes, and \$ is not an escape inside double quotes.
func quoteArg(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `"'$'"`).Replace(s) + `"`
}

// tmuxBatch is the commands a tmuxClient sends in one write. Each add that has a reply to
// read returns its index.
type tmuxBatch struct{ lines []string }

func (b *tmuxBatch) add(line string) int {
	b.lines = append(b.lines, line)
	return len(b.lines) - 1
}

// PaneSize replies "COLSxROWS".
func (b *tmuxBatch) PaneSize(pane string) int {
	return b.add("display-message -p -t " + pane + " '#{window_width}x#{window_height}'")
}

// Mode replies "x|y|cursor|appCursor|alternate|bracketedPaste|mouse|cols|rows|history".
func (b *tmuxBatch) Mode(pane string) int {
	return b.add("display-message -p -t " + pane + " '" + modeFormat + "'")
}

// PaneState replies in paneStateFormat.
func (b *tmuxBatch) PaneState(pane string) int {
	return b.add("display-message -p -t " + pane + " '" + paneStateFormat + "'")
}

func (b *tmuxBatch) Screen(pane string) int { return b.add("capture-pane -p -e -t " + pane) }

func (b *tmuxBatch) Scrollback(pane string, lines int) int {
	return b.add(fmt.Sprintf("capture-pane -p -e -S -%d -E -1 -t %s", lines, pane))
}

// hexKeys is the send-keys that puts raw into the pane's input byte for byte.
func hexKeys(pane string, raw []byte) []string {
	args := []string{"send-keys", "-H", "-t", pane}
	for _, c := range raw {
		args = append(args, fmt.Sprintf("%02x", c))
	}
	return args
}
