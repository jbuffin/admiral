package sessionhost

// Transitional: the launcher's session list and global environment still read tmux directly; they go when its callers take a Sessions func and a host-side environment read.

// SessionRowsAt lists (session name, @admiral-name) pairs on the socket; a server that is not running has none.
func SessionRowsAt(tmux, sock string) ([][2]string, error) {
	return NewServer(tmux, sock).SessionRows()
}

// GlobalEnvNamesAt names the server's global environment; a server that is not up yet is an error.
func GlobalEnvNamesAt(tmux, sock string) ([]string, error) {
	return NewServer(tmux, sock).GlobalEnvNames()
}
