//go:build unix

package childproc

import (
	"errors"
	"syscall"
)

// handle is the process group's id; 0 until the command starts.
type handle struct{ pgid int }

func sysProcAttr(bool) *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func (t *Tree) adopt() error {
	t.handle.pgid = t.cmd.Process.Pid
	return nil
}

func (t *Tree) kill() error { return t.signal(syscall.SIGKILL) }

// A close of a process group releases nothing.
func (t *Tree) release() error { return nil }

// A group id of 0 would signal our own group.
func (t *Tree) signal(sig syscall.Signal) error {
	if t.handle.pgid <= 0 {
		return nil
	}
	return syscall.Kill(-t.handle.pgid, sig)
}

// Signal sends sig to the whole tree.
func (t *Tree) Signal(sig syscall.Signal) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	return t.signal(sig)
}

// Stop asks the whole tree to end, without waiting for it.
func (t *Tree) Stop() error { return t.Signal(syscall.SIGTERM) }

// Alive reports whether a process we may signal has this pid; a zombie counts.
func Alive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

// KillPID kills one process, not what it started.
func KillPID(pid int) error {
	if pid <= 0 {
		return errors.New("childproc: no pid to kill")
	}
	return syscall.Kill(pid, syscall.SIGKILL)
}
