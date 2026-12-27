package proctree

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Parent reads a process's parent from one snapshot of the process table, for DescendsFrom.
func Parent(context.Context) func(int) (int, bool) {
	parents := snapshot()
	return ParentByStartTime(func(pid int) (int, bool) { n, ok := parents[pid]; return n, ok }, created)
}

// snapshot is each process's parent; empty when the table cannot be read.
func snapshot() map[int]int {
	parents := map[int]int{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return parents
	}
	defer windows.CloseHandle(snap)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		parents[int(entry.ProcessID)] = int(entry.ParentProcessID)
	}
	return parents
}

func created(pid int) (time.Time, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	made, err := creation(h)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, made.Nanoseconds()), true
}

func creation(h windows.Handle) (windows.Filetime, error) {
	var made, exited, kernel, user windows.Filetime
	err := windows.GetProcessTimes(h, &made, &exited, &kernel, &user)
	return made, err
}
