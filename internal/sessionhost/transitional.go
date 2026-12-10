package sessionhost

// Transitional: the launcher's session list still reads tmux directly; it goes when its callers take a Sessions func.

// SessionRowsAt lists (session name, @admiral-name) pairs on the socket; a server that is not running has none.
//
// Transitional: it goes when the launcher takes every taken name from a Sessions func.
func SessionRowsAt(tmux, sock string) ([][2]string, error) {
	return NewServer(tmux, sock).SessionRows()
}
