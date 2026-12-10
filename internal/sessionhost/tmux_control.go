package sessionhost

import "context"

// TmuxControl is the tmux-only path the bridge drives a session's terminal through. It is
// transitional: it lasts until the bridge joins panes.
type TmuxControl struct{ tmux, sock string }

func NewTmuxControl(tmux, sock string) TmuxControl { return TmuxControl{tmux: tmux, sock: sock} }

// PinnedSizes is a batch that holds every window of session at the size it has now. Read it
// before Attach: afterwards the windows may already be resized.
func (t TmuxControl) PinnedSizes(session string) TmuxBatch {
	var b TmuxBatch
	for _, w := range NewServer(t.tmux, t.sock).keepingTMUXEnv().stderrErrors().WindowSizes(session) {
		b.ResizeWindow(w.ID, w.Cols, w.Rows)
	}
	return b
}

// Attach attaches a control client to the session of exactly this name.
func (t TmuxControl) Attach(session string, notify func(line string)) (*TmuxClient, error) {
	return attachControl(t.tmux, t.sock, "="+session+":", notify)
}

func (t TmuxControl) setup() Server {
	return NewServer(t.tmux, t.sock).withoutUTF8().keepingTMUXEnv()
}

func (t TmuxControl) HasSession(ctx context.Context, name string) bool {
	return t.setup().HasSession(ctx, name)
}

func (t TmuxControl) StartDetached(name string, cols, rows int, env, argv []string) error {
	return t.setup().StartDetached(name, cols, rows, env, argv)
}
