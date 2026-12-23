package conptyhost

import "github.com/jbuffin/admiral/internal/sessionhost"

// resizeScreen sizes the emulator. A taller or wider main screen gets its spare rows at the bottom, as
// conhost gives them: the emulator pulls history down only while the cursor is on the last row, so the
// cursor is off it while the screen grows a row or more, and only then widens. The alternate screen and
// a one-row screen have nowhere to move it.
func (p *pane) resizeScreen(size sessionhost.Size) {
	at, width, height := p.term.CursorPosition(), p.term.Width(), p.term.Height()
	if (size.Rows > height || size.Cols > width) && at.Y == height-1 && at.Y > 0 && !p.term.IsAltScreen() {
		pending := p.term.CursorPendingWrap()
		p.term.RestoreCursorPosition(at.X, at.Y-1)
		p.term.Resize(width, max(size.Rows, height+1))
		p.term.RestoreCursorPosition(at.X, at.Y)
		p.term.RestoreCursorPendingWrap(pending)
	}
	p.term.Resize(size.Cols, size.Rows)
}

// repainter is a process whose terminal repaints its screen after a resize, as a pseudoconsole does.
type repainter interface{ repaints() }

// resizeLive sizes the screen of a running program, and remembers a grow until its repaint.
func (p *pane) resizeLive(size sessionhost.Size) {
	width, height := p.term.Width(), p.term.Height()
	p.resizeScreen(size)
	switch _, repaints := p.proc.(repainter); {
	case size.Cols < width || size.Rows < height:
		p.grewFrom = 0
	case repaints && p.grewFrom == 0 && size.Rows > height && height > 1 && p.term.CursorPosition().Y < height:
		p.grewFrom = height
	}
}

// scrollOvershoot scrolls off the lines that ran past the old height before the program's terminal had
// grown: it scrolled them, and its repaint would otherwise overwrite as many rows at the top.
func (p *pane) scrollOvershoot() {
	height := p.grewFrom
	p.grewFrom = 0
	if height == 0 || p.term.IsAltScreen() || p.term.CursorPosition().Y < height {
		return
	}
	size := sessionhost.Size{Cols: p.term.Width(), Rows: p.term.Height()}
	p.term.Resize(size.Cols, height)
	p.resizeScreen(size)
}
