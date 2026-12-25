package launcher

import "github.com/jbuffin/admiral/internal/conpty"

// pipeLine is how long argv's command line is as a session host's pane gets it, and whether Windows refuses that.
func (l *Launcher) pipeLine(argv []string) (int, bool) {
	measure := l.LineLength
	if measure == nil {
		measure = conpty.LineLength
	}
	n := measure(argv)
	return n, n > conpty.MaxLine
}
