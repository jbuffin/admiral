//go:build windows

package childproc

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// handle is the job object; 0 until the command starts and after Close.
type handle struct{ job windows.Handle }

// Suspended, so the process can't start a child before it is in the job object.
// A group of its own also turns Ctrl-C off for the child, so only a caller that asks gets one.
func sysProcAttr(group bool) *syscall.SysProcAttr {
	flags := uint32(windows.CREATE_SUSPENDED)
	if group {
		flags |= windows.CREATE_NEW_PROCESS_GROUP
	}
	return &syscall.SysProcAttr{CreationFlags: flags}
}

// adopt puts the suspended process into a new job object and lets it run.
func (t *Tree) adopt() (err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("childproc: create job object: %w", err)
	}
	defer func() {
		if err != nil {
			_ = windows.CloseHandle(job)
		}
	}()
	if !t.keep {
		if err := limitJob(job); err != nil {
			return fmt.Errorf("childproc: set job object limits: %w", err)
		}
	}
	// The pid can't be reused here: cmd.Process holds a handle to it.
	pid := uint32(t.cmd.Process.Pid)
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("childproc: open process: %w", err)
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		return fmt.Errorf("childproc: assign to job object: %w", err)
	}
	if err := resume(pid); err != nil {
		return fmt.Errorf("childproc: resume: %w", err)
	}
	t.handle.job = job
	return nil
}

// limitJob makes closing the job end every process in it.
func limitJob(job windows.Handle) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	// Pinned: the call takes a uintptr, which would not follow info if a growing stack moved it.
	var pin runtime.Pinner
	pin.Pin(&info)
	defer pin.Unpin()
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

// Every thread of pid is resumed: exec keeps no handle to the main one, and an injected thread may be listed first.
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	entry := windows.ThreadEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	found := false
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		if err := resumeThread(entry.ThreadID); err != nil {
			return err
		}
		found = true
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	if !found {
		return fmt.Errorf("no thread of process %d", pid)
	}
	return nil
}

func resumeThread(id uint32) error {
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, id)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(thread)
	_, err = windows.ResumeThread(thread)
	return err
}

func (t *Tree) kill() error {
	if t.handle.job == 0 {
		return nil
	}
	return windows.TerminateJobObject(t.handle.job, 1)
}

func (t *Tree) release() error {
	if t.handle.job == 0 {
		return nil
	}
	job := t.handle.job
	t.handle.job = 0
	return windows.CloseHandle(job)
}

// Stop sends a console break to a tree with a group of its own; any other has no graceful step, so a caller goes straight to Kill.
func (t *Tree) Stop() error {
	if !t.group {
		return errors.ErrUnsupported
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.handle.job == 0 {
		return nil
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(t.cmd.Process.Pid))
}

// Alive reports whether a process we may open has this pid and is still running.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	event, err := windows.WaitForSingleObject(h, 0)
	return err == nil && event == uint32(windows.WAIT_TIMEOUT)
}

// KillPID kills one process, not what it started.
func KillPID(pid int) error {
	if pid <= 0 {
		return errors.New("childproc: no pid to kill")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer p.Release()
	return p.Kill()
}
