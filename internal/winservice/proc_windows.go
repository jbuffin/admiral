package winservice

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// System is the real process table.
type System struct{}

// CurrentSID is the user this process runs as.
func CurrentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("find the current user: %w", err)
	}
	return user.User.Sid.String(), nil
}

// Elevated reports whether this process runs as administrator.
func Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// SchtasksPath is asked of Windows: an elevated caller's PATH or SystemRoot may name another program.
func SchtasksPath() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return filepath.Join(dir, "schtasks.exe")
}

type process struct {
	pid    uint32
	handle windows.Handle
}

func (p process) PID() int { return int(p.pid) }

func (p process) Wait(d time.Duration) bool {
	event, err := windows.WaitForSingleObject(p.handle, uint32(d.Milliseconds()))
	return err == nil && event == windows.WAIT_OBJECT_0
}

func (p process) Kill() error { return windows.TerminateProcess(p.handle, 1) }

func (p process) Close() { _ = windows.CloseHandle(p.handle) }

func (p process) created() (int64, error) {
	var created, exited, kernel, user windows.Filetime
	err := windows.GetProcessTimes(p.handle, &created, &exited, &kernel, &user)
	return created.Nanoseconds(), err
}

// user is who the process runs as.
func (p process) user() (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(p.handle, windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// args is the command line the process was started with.
func (p process) args() ([]string, error) {
	var size uint32
	err := windows.NtQueryInformationProcess(p.handle, windows.ProcessCommandLineInformation, nil, 0, &size)
	if size == 0 {
		if err == nil {
			return someArgs(nil, nil)
		}
		return nil, fmt.Errorf("no command line: %w", err)
	}
	// Of uint64, to align the string header at its start.
	buf := make([]uint64, size/8+1)
	err = windows.NtQueryInformationProcess(p.handle, windows.ProcessCommandLineInformation,
		unsafe.Pointer(&buf[0]), uint32(len(buf)*8), &size)
	if err != nil {
		return nil, err
	}
	return someArgs(windows.DecomposeCommandLine((*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()))
}

// named lists the processes whose program is name.
func named(name string) ([]uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var found []uint32
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			found = append(found, entry.ProcessID)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return found, nil
}

// open holds pid for waiting and terminating; ok is false for one that has gone.
func open(pid uint32) (p process, ok bool, err error) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return process{}, false, nil
	}
	if err != nil {
		return process{}, false, fmt.Errorf("open process %d: %w", pid, err)
	}
	return process{pid, h}, true, nil
}

// enableDebug lets an administrator open another user's processes, until off: an elevated token holds the right
// switched off.
func enableDebug() (off func(), err error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString("SeDebugPrivilege")
	if err != nil {
		token.Close()
		return nil, err
	}
	state := windows.Tokenprivileges{PrivilegeCount: 1}
	state.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	err = windows.LookupPrivilegeValue(nil, name, &state.Privileges[0].Luid)
	if err == nil {
		err = windows.AdjustTokenPrivileges(token, false, &state, 0, nil, nil)
	}
	if err != nil {
		token.Close()
		return nil, err
	}
	return func() {
		state.Privileges[0].Attributes = 0
		_ = windows.AdjustTokenPrivileges(token, false, &state, 0, nil, nil)
		token.Close()
	}, nil
}

// lookup holds sid's processes running image that also pass is. Everything is judged through the handle that is
// kept, so no other process can take over the PID in between.
func lookup(sid, image string, within time.Duration, is func(process) (bool, error)) ([]Proc, error) {
	self, err := CurrentSID()
	if err != nil {
		return nil, err
	}
	if sid != self && Elevated() {
		off, err := enableDebug()
		if err != nil {
			return nil, fmt.Errorf("get the right to stop another user's Admiral: %w", err)
		}
		defer off()
	}
	var asked windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&asked)
	pids, err := named(image)
	if err != nil {
		return nil, err
	}
	var found []Proc
	fail := func(err error) ([]Proc, error) {
		for _, p := range found {
			p.Close()
		}
		return nil, err
	}
	for _, pid := range pids {
		p, ok, err := open(pid)
		// Unopened and not an administrator: it is someone else's, unless we are asking about someone else.
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) && sid == self {
			continue
		}
		if err != nil {
			return fail(err)
		}
		if !ok {
			continue
		}
		match, err := func() (bool, error) {
			born, err := p.created()
			// A later one took the PID of the process the snapshot named.
			if err != nil || born > asked.Nanoseconds() {
				return false, err
			}
			who, err := p.user()
			if err != nil || who != sid {
				return false, err
			}
			return is(p)
		}()
		wanted, err := judge(p, match, err, within)
		if err != nil {
			p.Close()
			return fail(fmt.Errorf("look at process %d: %w", pid, err))
		}
		if !wanted {
			p.Close()
			continue
		}
		found = append(found, p)
	}
	return found, nil
}

// Supervisors finds the admiralw.exe processes of sid.
func (System) Supervisors(sid string, within time.Duration) ([]Proc, error) {
	return lookup(sid, "admiralw.exe", within, func(process) (bool, error) { return true, nil })
}

// Servers finds the supervised admiral.exe processes of sid, whether or not their supervisor is still there.
func (System) Servers(sid string, within time.Duration) ([]Proc, error) {
	return lookup(sid, "admiral.exe", within, func(p process) (bool, error) {
		args, err := p.args()
		return err == nil && slices.Contains(args, SupervisedFlag), err
	})
}
