package winservice

import (
	"errors"
	"fmt"
	"path/filepath"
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

// named lists the processes whose program is name, with each one's parent.
func named(name string) (map[uint32]uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	found := map[uint32]uint32{}
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			found[entry.ProcessID] = entry.ParentProcessID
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

// enableDebug lets an administrator open another user's processes: an elevated token holds the right switched off.
func enableDebug() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeDebugPrivilege")
	if err != nil {
		return err
	}
	state := windows.Tokenprivileges{PrivilegeCount: 1}
	state.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.LookupPrivilegeValue(nil, name, &state.Privileges[0].Luid); err != nil {
		return err
	}
	return windows.AdjustTokenPrivileges(token, false, &state, 0, nil, nil)
}

// owner is the user a process runs as.
func owner(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// Supervisors finds the admiralw.exe processes of sid.
func (System) Supervisors(sid string) ([]Proc, error) {
	all, err := named("admiralw.exe")
	if err != nil {
		return nil, err
	}
	self, err := CurrentSID()
	if err != nil {
		return nil, err
	}
	if sid != self && Elevated() {
		if err := enableDebug(); err != nil {
			return nil, fmt.Errorf("get the right to stop another user's Admiral: %w", err)
		}
	}
	var found []Proc
	for pid := range all {
		who, err := owner(pid)
		if err != nil {
			// Unread and not an administrator: it is someone else's, unless we are asking about someone else.
			if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) && sid == self {
				continue
			}
			return nil, fmt.Errorf("read the user of process %d: %w", pid, err)
		}
		if who != sid {
			continue
		}
		p, ok, err := open(pid)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, p)
		}
	}
	return found, nil
}

// Servers finds the admiral.exe processes supervisor started; its open handle keeps its PID from being reused.
func (System) Servers(supervisor Proc) ([]Proc, error) {
	parent, ok := supervisor.(process)
	if !ok {
		return nil, errors.New("not a process of this table")
	}
	born, err := parent.created()
	if err != nil {
		return nil, err
	}
	all, err := named("admiral.exe")
	if err != nil {
		return nil, err
	}
	var found []Proc
	for pid, ppid := range all {
		if ppid != parent.pid {
			continue
		}
		p, ok, err := open(pid)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		// An older process only names a parent that had this PID before.
		if at, err := p.created(); err != nil || at < born {
			p.Close()
			continue
		}
		found = append(found, p)
	}
	return found, nil
}
