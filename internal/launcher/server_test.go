package launcher

import "github.com/jbuffin/admiral/internal/sessionhost"

// server is the one-shot tmux client the tests read the launcher's sessions with.
func (l *Launcher) server() sessionhost.Server { return sessionhost.NewServer(l.Tmux, l.Socket) }
