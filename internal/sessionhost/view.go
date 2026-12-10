package sessionhost

import (
	"context"
	"errors"
)

// View is one viewer of a pane. A pane is focused while at least one View on it is open.
type View interface {
	// Snapshot is the pane as Join found it.
	Snapshot() PaneSnapshot
	// Output is the pane's bytes from exactly where the snapshot ends.
	Output() <-chan []byte
	// Sized gives the pane's new size after it changes.
	Sized() <-chan Size
	// Done closes when the pane's window is gone; a dead pane kept on screen is not gone.
	Done() <-chan struct{}
	// Leave ends the View; calling it again does nothing.
	Leave()
}

// PaneSnapshot is a pane's rows with their SGR, its cursor, size and modes.
type PaneSnapshot struct {
	Screen     string // the visible rows, newline-separated
	Scrollback string // the rows above them, empty on the alternate screen
	Cursor     Cursor
	Size       Size
	Modes      Modes
}

// Cursor is zero-based within the screen.
type Cursor struct {
	X, Y    int
	Visible bool
}

// Modes are the terminal modes the pane's program turned on; Focus is ?1004.
type Modes struct {
	Alternate, ApplicationCursor, BracketedPaste, Mouse, Focus bool
}

var errNoJoin = errors.New("sessionhost: Join is not implemented")

func (h *tmuxHost) Join(context.Context, PaneID) (View, error) { return nil, errNoJoin }
