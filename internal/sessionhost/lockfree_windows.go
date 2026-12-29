//go:build windows

package sessionhost

// flockFree has nothing to wait for: no tmux server, and so no lock, on Windows.
func flockFree(string) <-chan struct{} {
	free := make(chan struct{})
	close(free)
	return free
}
