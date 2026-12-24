package conptyhost

import (
	"slices"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"tuios.dev/vt"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

const (
	// retainedLines is what a pane keeps; a join sends the last sentLines of them, as tmux's viewer does.
	retainedLines = 10_000
	sentLines     = 2_000

	// drainWait bounds the wait for the last output of a program that has ended.
	drainWait = 2 * time.Second

	// lagWait bounds the last writes to a viewer that fell behind.
	lagWait = 10 * time.Second

	focusIn, focusOut = "\x1b[I", "\x1b[O"

	// enterWait is between a pasted message and its Enter.
	enterWait = 400 * time.Millisecond
)

// screen is what a pane shows and who is watching it, all guarded by host.mu.
type screen struct {
	term  *vt.Emulator
	joins map[*join]struct{}
	// focusAsked is the program's ?1004, and focused what it was last told.
	focusAsked, focused bool
	rang                bool
	// grewFrom is the height the screen had before a grow whose repaint has not begun, or 0.
	grewFrom int
}

func (p *pane) newScreen() {
	term := vt.NewEmulator(p.size.Cols, p.size.Rows)
	term.SetScrollbackMaxLines(retainedLines)
	// Unanswered uploads never open a path; files-elsewhere would still claim OK for ones nothing renders.
	term.SetKittyUploadAnswers(false)
	term.SetCallbacks(vt.Callbacks{
		Bell:        func() { p.rang = true },
		EnableMode:  func(m ansi.Mode) { p.askFocus(m, true) },
		DisableMode: func(m ansi.Mode) { p.askFocus(m, false) },
	})
	// A repaint begins by positioning the cursor; false leaves the positioning to the emulator.
	term.RegisterCsiHandler('H', func(ansi.Params) bool {
		p.scrollOvershoot()
		return false
	})
	p.screen = screen{term: term, joins: map[*join]struct{}{}}
}

// askFocus tells a program that turns focus reporting on with nobody watching that it has no focus.
func (p *pane) askFocus(mode ansi.Mode, on bool) {
	if mode != ansi.ModeFocusEvent || on == p.focusAsked {
		return
	}
	p.focusAsked = on
	if !on {
		return
	}
	p.focused = len(p.joins) > 0
	if !p.focused {
		p.answerProgram([]byte(focusOut))
	}
}

// watched follows a join coming or going.
func (p *pane) watched() {
	viewed := len(p.joins) > 0
	if !p.focusAsked || p.Dead || viewed == p.focused {
		return
	}
	p.focused = viewed
	if viewed {
		p.answerProgram([]byte(focusIn))
	} else {
		p.answerProgram([]byte(focusOut))
	}
}

// answerProgram types what the terminal itself says, and drops it rather than wait for room.
func (p *pane) answerProgram(data []byte) {
	if len(data) > 0 {
		p.input.pushAnswer(data)
	}
}

// read feeds the screen and its viewers until the program's output ends.
func (h *Host) read(p *pane, ended chan<- struct{}) {
	defer close(ended)
	buf := make([]byte, 32<<10)
	for {
		n, err := p.proc.Read(buf)
		if n > 0 {
			h.feed(p, slices.Clone(buf[:n]))
		}
		if err != nil {
			return
		}
	}
}

func (h *Host) feed(p *pane, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, _ = p.term.Write(data)
	// The host answers queries, watched or not, so no program waits on a viewer.
	p.answerProgram(p.term.TakeResponses())
	for j := range p.joins {
		if !j.output(data) {
			delete(p.joins, j)
			p.watched()
		}
	}
	if p.rang {
		p.rang = false
		h.ring(p)
	}
}

func (h *Host) ring(p *pane) {
	p.Options["bell"] = strconv.FormatInt(time.Now().UnixNano(), 10)
	// The server only flags ships, so a Codex boat marks itself unless it already asks or rests, as on tmux.
	if p.Window["crew-name"] != "" && p.Window["harness"] == "codex" && p.Options["state"] != "needs_you" && p.Options["state"] != sessionhost.CrewIdle {
		p.Options["reason"], p.Options["state"] = "bell", "needs_you"
	}
	if s, found, err := h.find(p.ID); err == nil && found == p {
		h.publish(s.name)
	}
}

// snapshot is the screen where the output after it starts.
func (p *pane) snapshot() pipeproto.Screen {
	modes := p.term.GetModes()
	cursor := p.term.CursorPosition()
	if p.term.CursorPendingWrap() {
		cursor.X = p.term.Width()
	}
	out := pipeproto.Screen{
		Event: pipeproto.EventScreen, Screen: strings.Join(p.rows((*uv.Line).Render), "\n"),
		Cursor: pipeproto.Cursor{X: cursor.X, Y: cursor.Y, Visible: !p.term.IsCursorHidden()},
		Cols:   p.term.Width(), Rows: p.term.Height(),
		Modes: pipeproto.ScreenModes{
			Alternate: p.term.IsAltScreen(), ApplicationCursor: modes[1], BracketedPaste: modes[2004],
			Mouse: p.term.HasMouseMode(), Focus: p.focusAsked,
		},
	}
	if !out.Modes.Alternate {
		var history []string
		for i := max(0, p.term.ScrollbackLen()-sentLines); i < p.term.ScrollbackLen(); i++ {
			line := trimmed(p.term.ScrollbackLine(i))
			history = append(history, line.Render())
		}
		out.Scrollback = strings.Join(history, "\n")
	}
	return out
}

// rows is every row of the screen, as render gives it.
func (p *pane) rows(render func(*uv.Line) string) []string {
	rows := make([]string, p.term.Height())
	for y := range rows {
		line := make(uv.Line, p.term.Width())
		for x := range line {
			if c := p.term.CellAt(x, y); c != nil {
				line[x] = *c
			}
		}
		line = trimmed(line)
		rows[y] = render(&line)
	}
	return rows
}

// trimmed drops the padding after a row's text; a styled blank is not padding.
func trimmed(line uv.Line) uv.Line {
	for len(line) > 0 && (line[len(line)-1].IsZero() || line[len(line)-1].Equal(&uv.EmptyCell)) {
		line = line[:len(line)-1]
	}
	return line
}
