// Package childproc exists so that ending a command also ends everything it started.
package childproc

import (
	"os/exec"
	"sync"
)

// Tree is a command and the processes it starts.
type Tree struct {
	cmd   *exec.Cmd
	keep  bool
	group bool

	mu     sync.Mutex
	closed bool
	handle handle
}

type Option func(*Tree)

// KeepOnClose leaves what the command left behind running after Close; Kill and a canceled context still end it.
func KeepOnClose() Option { return func(t *Tree) { t.keep = true } }

// NewProcessGroup lets Stop reach the command's tree on Windows without reaching this process; Unix always does.
func NewProcessGroup() Option { return func(t *Tree) { t.group = true } }

// New prepares cmd, which must then start through the Tree: on Windows it is born suspended.
func New(cmd *exec.Cmd, opts ...Option) *Tree {
	t := &Tree{cmd: cmd}
	for _, o := range opts {
		o(t)
	}
	cmd.SysProcAttr = sysProcAttr(t.group)
	if cmd.Cancel != nil {
		cmd.Cancel = t.Kill
	}
	return t
}

// Start starts the command. The caller still calls cmd.Wait, and Close when done.
func (t *Tree) Start() error {
	// Held across the start, so a Cancel that fires at once waits until there is a tree to kill.
	t.mu.Lock()
	if err := t.cmd.Start(); err != nil {
		t.mu.Unlock()
		return err
	}
	err := t.adopt()
	t.mu.Unlock()
	if err != nil {
		// Unlocked first: Wait waits for a pending Cancel, which takes the lock.
		_ = t.cmd.Process.Kill()
		_ = t.cmd.Wait()
	}
	return err
}

// Run starts the command, waits for it and closes the tree.
func (t *Tree) Run() error {
	if err := t.Start(); err != nil {
		return err
	}
	defer t.Close()
	return t.cmd.Wait()
}

// Kill ends the whole tree, including what outlived the command. After Close it does nothing.
func (t *Tree) Kill() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	return t.kill()
}

// Close ends leftovers on Windows (kill-on-close job object, unless KeepOnClose) and kills nothing on Unix.
func (t *Tree) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	return t.release()
}
