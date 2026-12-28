package main

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// console reports whether this process shares its parent's console or shows a window of its own.
func console() string {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	var pids [4]uint32
	attached, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	window, _, _ := kernel.NewProc("GetConsoleWindow").Call()
	visible := window != 0 && windows.IsWindowVisible(windows.HWND(window))
	if attached <= 1 && !visible {
		return "console=none"
	}
	return fmt.Sprintf("console=shared by %d, visible window %v", attached, visible)
}
