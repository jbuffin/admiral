//go:build unix

package tmuxtest

// sampler is the command that takes a stack of a tmux server, as an argv, or nil where the platform has none.
var sampler = func(pid int) []string { return nil }

// killBound is how long Reap waits for a server to answer kill-server before it falls back to a signal.
var killBound = exitBound
