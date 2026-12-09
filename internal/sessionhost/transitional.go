package sessionhost

// Transitional: the launcher's session list and global environment still read tmux directly; they go when its callers take a Sessions func and a host-side environment read.

// SessionRowsAt lists (session name, @admiral-name) pairs on the socket; a server that is not running has none.
//
// Transitional: it goes when the launcher takes every taken name from a Sessions func.
func SessionRowsAt(tmux, sock string) ([][2]string, error) {
	return NewServer(tmux, sock).SessionRows()
}

// GlobalEnvNamesAt names the server's global environment; a server that is not up yet is an error.
//
// Transitional: it goes when the launcher reads the global environment through the host.
func GlobalEnvNamesAt(tmux, sock string) ([]string, error) {
	return NewServer(tmux, sock).GlobalEnvNames()
}
