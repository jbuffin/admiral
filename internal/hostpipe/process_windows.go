package hostpipe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Open readies this build's copy under the home at dir and returns the server's hold on that home's host.
func Open(dir, version string) (*Client, error) {
	// The host starts in dir and tells its panes this spelling, so a relative one would name another folder.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("find the home: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find this executable: %w", err)
	}
	copied, err := Prepare(dir, self, version)
	if err != nil {
		return nil, err
	}
	system := windowsSystem(dir)
	system.Restore = func(copied string) error { return Restore(dir, self, version, copied) }
	return New(system, copied, version), nil
}

func windowsSystem(dir string) System {
	return System{
		Dial:   func(ctx context.Context) (net.Conn, error) { return Dial(ctx, dir) },
		Launch: func(ctx context.Context, exe string) error { return launch(ctx, exe, dir) },
		Server: serverOf,
		After:  time.After,
	}
}

// launch starts exe as the host of the home at dir, so that it outlives this process.
func launch(ctx context.Context, exe, dir string) error {
	ready, told, err := os.Pipe()
	if err != nil {
		return err
	}
	handle := windows.Handle(told.Fd())
	if err := windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return errors.Join(err, ready.Close(), told.Close())
	}
	start := func(flags uint32) (*exec.Cmd, error) {
		// Not the child-process helper, whose job ends what it holds when this process does.
		cmd := exec.Command(exe, "host", "--ready", strconv.FormatUint(uint64(handle), 10))
		cmd.Dir = dir
		cmd.Env = append(childenv.Base(), "ADMIRAL_HOME="+dir)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(handle)}}
		return cmd, cmd.Start()
	}
	const detached = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	cmd, err := start(detached | windows.CREATE_BREAKAWAY_FROM_JOB)
	// A job that allows no breakaway refuses the whole start; Task Scheduler's is one.
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		cmd, err = start(detached)
	}
	// The host now holds the only writing end, so its exit ends the read.
	if closed := told.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return errors.Join(err, ready.Close())
	}
	if err := cmd.Process.Release(); err != nil {
		return errors.Join(err, ready.Close())
	}
	listening := make(chan error, 1)
	go func() {
		_, err := ready.Read(make([]byte, 1))
		_ = ready.Close()
		listening <- err
	}()
	select {
	case err := <-listening:
		if err != nil {
			return fmt.Errorf("the session host exited before it listened: %w", err)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var peekNamedPipe = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe")

// unlessClosed is err, or ErrNoHost if the server end of the pipe has closed.
func unlessClosed(pipe windows.Handle, err error) error {
	if ok, _, closed := peekNamedPipe.Call(uintptr(pipe), 0, 0, 0, 0, 0); ok == 0 {
		return fmt.Errorf("%w: its pipe closed: %w", sessionhost.ErrNoHost, closed)
	}
	return err
}

type serverProcess struct{ handle windows.Handle }

// serverOf asks Windows which process serves conn, which the host's own hello could get wrong.
func serverOf(conn net.Conn) (Process, error) {
	pipe, err := pipeHandle(conn)
	if err != nil {
		return nil, err
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(pipe, &pid); err != nil {
		return nil, unlessClosed(pipe, fmt.Errorf("ask which process serves the pipe: %w", err))
	}
	const access = windows.SYNCHRONIZE | windows.PROCESS_TERMINATE | windows.PROCESS_QUERY_LIMITED_INFORMATION
	h, err := windows.OpenProcess(access, false, pid)
	if err != nil {
		return nil, unlessClosed(pipe, fmt.Errorf("open process %d: %w", pid, err))
	}
	// The id could have passed to another process before it was opened; an open server end says it did not.
	if err := unlessClosed(pipe, nil); err != nil {
		return nil, errors.Join(err, windows.CloseHandle(h))
	}
	return serverProcess{handle: h}, nil
}

func (p serverProcess) Image() (string, error) {
	name := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(name))
	if err := windows.QueryFullProcessImageName(p.handle, 0, &name[0], &size); err != nil {
		return "", err
	}
	return windows.UTF16ToString(name[:size]), nil
}

func (p serverProcess) Wait(ctx context.Context) error {
	canceled, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(canceled)
	set := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(set); _ = windows.SetEvent(canceled) })
	defer func() {
		// The event stays open until nothing can set it.
		if !stop() {
			<-set
		}
	}()
	// The process is first, so one that exited as ctx ended reads as exited.
	got, err := windows.WaitForMultipleObjects([]windows.Handle{p.handle, canceled}, false, windows.INFINITE)
	switch {
	case err != nil:
		return err
	case got == windows.WAIT_OBJECT_0:
		return nil
	}
	return ctx.Err()
}

func (p serverProcess) Kill() error {
	err := windows.TerminateProcess(p.handle, 1)
	// Windows refuses to terminate a process already on its way out.
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil
	}
	return err
}

func (p serverProcess) Close() error { return windows.CloseHandle(p.handle) }
