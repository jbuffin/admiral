package conptyhost

import "github.com/jbuffin/admiral/internal/sessionhost"

// resizeScreen sizes the emulator. A taller main screen gets its new rows at the bottom, as conhost
// gives them: the emulator pulls history down only while the cursor is on the last row, so the cursor
// is off it while the screen grows. The alternate screen and a one-row screen have nowhere to move it.
func (p *pane) resizeScreen(size sessionhost.Size) {
	at, height := p.term.CursorPosition(), p.term.Height()
	if size.Rows > height && at.Y == height-1 && at.Y > 0 && !p.term.IsAltScreen() {
		pending := p.term.CursorPendingWrap()
		p.term.RestoreCursorPosition(at.X, at.Y-1)
		p.term.Resize(p.term.Width(), size.Rows)
		p.term.RestoreCursorPosition(at.X, at.Y)
		p.term.RestoreCursorPendingWrap(pending)
	}
	p.term.Resize(size.Cols, size.Rows)
}
