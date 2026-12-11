package sessionhost

import (
	"fmt"
	"strings"
)

// Control mode reads each line with tmux's own parser, so an argument that might carry a
// quote, a backslash or a $ goes through quoteArg.

const modeFormat = "#{cursor_x}|#{cursor_y}|#{cursor_flag}|#{keypad_cursor_flag}|#{alternate_on}|#{bracket_paste_flag}|#{mouse_any_flag}|#{window_width}|#{window_height}|#{history_size}"

func quoteArg(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`).Replace(s) + `"`
}

// TmuxBatch is the commands a TmuxClient sends in one write. Each add that has a reply to
// read returns its index.
type TmuxBatch struct{ lines []string }

func (b *TmuxBatch) add(line string) int {
	b.lines = append(b.lines, line)
	return len(b.lines) - 1
}

func (b *TmuxBatch) Len() int { return len(b.lines) }

// ResizeWindow sizes one window alone: a whole-client size would be followed
// by every window of the session.
func (b *TmuxBatch) ResizeWindow(window string, cols, rows int) int {
	return b.add(fmt.Sprintf("refresh-client -C %s:%dx%d", window, cols, rows))
}

// FirstPane replies "%pane @window" for the session's first window.
func (b *TmuxBatch) FirstPane(session string) int {
	return b.add("display-message -p -t " + quoteArg("="+session+":^") + " '#{pane_id} #{window_id}'")
}

// PaneSize replies "COLSxROWS".
func (b *TmuxBatch) PaneSize(pane string) int {
	return b.add("display-message -p -t " + pane + " '#{window_width}x#{window_height}'")
}

// Mode replies "x|y|cursor|appCursor|alternate|bracketedPaste|mouse|cols|rows|history".
func (b *TmuxBatch) Mode(pane string) int {
	return b.add("display-message -p -t " + pane + " '" + modeFormat + "'")
}

// PaneState replies in paneStateFormat.
func (b *TmuxBatch) PaneState(pane string) int {
	return b.add("display-message -p -t " + pane + " '" + paneStateFormat + "'")
}

func (b *TmuxBatch) Screen(pane string) int { return b.add("capture-pane -p -e -t " + pane) }

func (b *TmuxBatch) Scrollback(pane string, lines int) int {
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

func (b *TmuxBatch) SendBytes(pane string, raw []byte, chunk int) {
	for len(raw) > 0 {
		n := min(chunk, len(raw))
		var sb strings.Builder
		sb.WriteString("send-keys -H -t " + pane)
		for _, c := range raw[:n] {
			fmt.Fprintf(&sb, " %02x", c)
		}
		b.add(sb.String())
		raw = raw[n:]
	}
}
